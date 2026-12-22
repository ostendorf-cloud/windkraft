// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"context"
	"encoding/json"
	"math"
	"os/exec"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// quotaRefresh is how often `agy usage` runs at most. The heartbeat asks every 15 seconds.
const quotaRefresh = 5 * time.Minute

type quotaEntry struct {
	at     time.Time
	limits []Limit
}

var (
	quotaMu    sync.Mutex
	quotaCache = map[string]quotaEntry{}
)

// Limits asks `agy usage --json` for the limits of the account. The command calls no model and
// costs nothing. A program that is not signed in or does not answer gives read_failed. The
// answer is kept for five minutes, also when it is an error, so a host that is not signed in
// does not start the program at every heartbeat.
func (a Antigravity) Limits(ctx context.Context) []Limit {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	if e, ok := quotaCache[a.Binary]; ok && time.Since(e.at) < quotaRefresh {
		return e.limits
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	limits := unavailable(wire.LimitReadFailed)
	cmd := exec.CommandContext(cctx, a.Binary, "usage", "--json") //nolint:gosec // The program is the one of the adapter.
	cmd.WaitDelay = waitDelay
	if out, err := cmd.Output(); err == nil {
		limits = ParseAntigravityUsage(out, time.Now())
	}
	quotaCache[a.Binary] = quotaEntry{at: time.Now(), limits: limits}
	return limits
}

type usageBucket struct {
	ID                string   `json:"id"`
	Window            string   `json:"window"`
	RemainingFraction *float64 `json:"remaining_fraction"`
	ResetTime         string   `json:"reset_time"`
}

type usageOutput struct {
	Status  string `json:"status"`
	Command struct {
		Data struct {
			Groups []struct {
				Name    string        `json:"name"`
				Buckets []usageBucket `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// geminiGroup is the group of the models the adapter starts: the Gemini models. Its buckets are
// the five hour and the weekly window of the account. The group of Claude and GPT models has a
// separate quota that this adapter does not use, and each of its buckets is the limit of that group.
const geminiGroup = "Gemini Models"

// ParseAntigravityUsage reads the output of `agy usage --json` and returns what the program
// reports: the buckets "5h" and "weekly" of the Gemini models as the windows five_hour and
// week, with their reset time, and every bucket of another group as the limit of that group, named
// model:<group> <window>. It returns both main windows as read_failed when the status is not
// SUCCESS or the Gemini group has no bucket with a value.
func ParseAntigravityUsage(raw []byte, observed time.Time) []Limit {
	var u usageOutput
	if err := json.Unmarshal(raw, &u); err != nil || u.Status != "SUCCESS" {
		return unavailable(wire.LimitReadFailed)
	}
	out := unavailable(wire.LimitReadFailed)
	for _, g := range u.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.RemainingFraction == nil || *b.RemainingFraction < 0 || *b.RemainingFraction > 1 {
				continue
			}
			left := int(math.Floor(*b.RemainingFraction*100 + 1e-9))
			l := Limit{LeftPercent: &left, ObservedAt: at(observed.UTC())}
			if t, err := time.Parse(time.RFC3339, b.ResetTime); err == nil {
				l.ResetsAt = at(t.UTC())
			}
			switch {
			case g.Name == geminiGroup && b.Window == "5h":
				l.Window = WindowFiveHour
				out[0] = l
			case g.Name == geminiGroup && b.Window == "weekly":
				l.Window = WindowWeek
				out[1] = l
			case g.Name != geminiGroup && g.Name != "" && b.Window != "":
				l.Window = WindowModel + g.Name + " " + b.Window
				out = append(out, l)
			}
		}
	}
	return out
}
