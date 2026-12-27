// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"sort"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// codexRefresh is how often `codex app-server` runs at most. The heartbeat asks every 15 seconds.
const codexRefresh = 5 * time.Minute

type codexEntry struct {
	at     time.Time
	limits []Limit
}

// codexSlot keeps the answer for one login. Its lock is held while the program is asked, so one
// login never starts it twice and a slow one does not hold up another.
type codexSlot struct {
	mu    sync.Mutex
	entry codexEntry
}

var (
	codexMu    sync.Mutex
	codexCache = map[string]*codexSlot{}
)

func (c Codex) slot() *codexSlot {
	codexMu.Lock()
	defer codexMu.Unlock()
	key := c.Binary + "\x00" + c.Dir
	if codexCache[key] == nil {
		codexCache[key] = &codexSlot{}
	}
	return codexCache[key]
}

// Limits asks the official app server of Codex for the rate limits of the account the program
// is signed in with. The server starts for this one exchange, at most once in five minutes, and
// stops again. It calls no model and costs nothing. The answer is kept for the five minutes, also
// when it is an error, so a host that is signed out does not start the program at every heartbeat.
func (c Codex) Limits(ctx context.Context) []Limit {
	return c.LimitsWithHome(ctx, nil)
}

// LimitsWithHome prepares the private login only on a cache miss.
func (c Codex) LimitsWithHome(ctx context.Context, home func() ([]string, func(), error)) []Limit {
	s := c.slot()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.entry.at.IsZero() && time.Since(s.entry.at) < codexRefresh {
		return s.entry.limits
	}
	env := c.LoginEnv(os.Environ())
	if home != nil {
		local, done, err := home()
		if err != nil {
			return unavailable(wire.LimitReadFailed)
		}
		defer done()
		env = local
	}
	s.entry = codexEntry{limits: c.readLimits(ctx, env), at: time.Now()}
	return s.entry.limits
}

// codexRequests are the three lines the runner sends: the handshake and the read.
const codexRequests = `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"windkraft-runner","version":"1"}}}` + "\n" +
	`{"method":"initialized"}` + "\n" +
	`{"id":2,"method":"account/rateLimits/read"}` + "\n"

func (c Codex) readLimits(ctx context.Context, env []string) []Limit {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, c.Binary, "app-server") //nolint:gosec // The program is the one of the adapter.
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return unavailable(wire.LimitReadFailed)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return unavailable(wire.LimitReadFailed)
	}
	if err := cmd.Start(); err != nil {
		return unavailable(wire.LimitReadFailed)
	}
	// A child of the program can hold the output open after the program was killed, so the end of
	// the context closes it. WaitDelay does not cover this: the read happens before Wait.
	defer context.AfterFunc(cctx, func() { _ = stdout.Close() })()
	defer func() {
		_ = stdin.Close()
		cancel()
		_ = cmd.Wait()
	}()
	if _, err := io.WriteString(stdin, codexRequests); err != nil {
		return unavailable(wire.LimitReadFailed)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		if limits, ok := ParseCodexRateLimits(sc.Bytes(), time.Now()); ok {
			return limits
		}
	}
	return unavailable(wire.LimitReadFailed)
}

type codexWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins *int64   `json:"windowDurationMins"`
	ResetsAt           *int64   `json:"resetsAt"`
}

type codexSnapshot struct {
	LimitID   *string      `json:"limitId"`
	LimitName *string      `json:"limitName"`
	Primary   *codexWindow `json:"primary"`
	Secondary *codexWindow `json:"secondary"`
}

// ParseCodexRateLimits reads one line of the app server. It returns false for a line that is not
// the answer to the rate limit read, which has the id 2. An error answer, such as the one of a host
// that is signed out, gives both main windows with the reason read_failed.
//
// The windows of the main bucket are told apart by their length: up to six hours is the five
// hour window, a week or more is the week. A window of any other length is dropped. A further
// bucket with a name, which Codex keeps for a model of its own, becomes the limit of that model: its
// tightest window.
func ParseCodexRateLimits(line []byte, observed time.Time) ([]Limit, bool) {
	var msg struct {
		ID     *int            `json:"id"`
		Error  json.RawMessage `json:"error"`
		Result *struct {
			RateLimits        *codexSnapshot           `json:"rateLimits"`
			RateLimitsByLimit map[string]codexSnapshot `json:"rateLimitsByLimitId"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &msg); err != nil || msg.ID == nil || *msg.ID != 2 {
		return nil, false
	}
	if len(msg.Error) > 0 && string(msg.Error) != "null" || msg.Result == nil || msg.Result.RateLimits == nil {
		return unavailable(wire.LimitReadFailed), true
	}
	out := unavailable(wire.LimitNotReported)
	mainLimit := msg.Result.RateLimits
	for _, w := range []*codexWindow{mainLimit.Primary, mainLimit.Secondary} {
		window, l, ok := codexLimit(w, observed)
		if !ok {
			continue
		}
		switch window {
		case WindowFiveHour:
			out[0] = l
		case WindowWeek:
			out[1] = l
		}
	}
	names := make([]string, 0, len(msg.Result.RateLimitsByLimit))
	for id := range msg.Result.RateLimitsByLimit {
		names = append(names, id)
	}
	sort.Strings(names)
	for _, id := range names {
		s := msg.Result.RateLimitsByLimit[id]
		if s.LimitName == nil || *s.LimitName == "" || (mainLimit.LimitID != nil && s.LimitID != nil && *s.LimitID == *mainLimit.LimitID) {
			continue
		}
		var tightest *Limit
		for _, w := range []*codexWindow{s.Primary, s.Secondary} {
			if _, l, ok := codexLimit(w, observed); ok && (tightest == nil || *l.LeftPercent < *tightest.LeftPercent) {
				tightest = &l
			}
		}
		if tightest != nil {
			tightest.Window = WindowModel + *s.LimitName
			out = append(out, *tightest)
		}
	}
	return out, true
}

// codexLimit turns a window of the app server into a limit and the name of the window its length tells.
func codexLimit(w *codexWindow, observed time.Time) (string, Limit, bool) {
	if w == nil || w.UsedPercent == nil || w.WindowDurationMins == nil {
		return "", Limit{}, false
	}
	var window string
	switch mins := *w.WindowDurationMins; {
	case mins > 0 && mins <= 360:
		window = WindowFiveHour
	case mins >= 7*24*60:
		window = WindowWeek
	default:
		return "", Limit{}, false
	}
	left := leftFromUsed(*w.UsedPercent)
	l := Limit{Window: window, LeftPercent: &left, ObservedAt: at(observed.UTC())}
	if w.ResetsAt != nil && *w.ResetsAt > 0 {
		l.ResetsAt = at(time.Unix(*w.ResetsAt, 0).UTC())
	}
	return window, l, true
}
