// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

const (
	// usageName is the file in the run directory that holds the requests of the run.
	usageName = "usage.jsonl"
	// usageBodyLimit is the largest export the receiver reads.
	usageBodyLimit = 16 << 20
	// usageLineLimit is the most lines the file holds. A request beyond it counts in no sum.
	usageLineLimit = 200000
	// usageSeenLimit is how many request ids the receiver remembers to skip a repeat.
	usageSeenLimit = 400000
)

// usageLine is one line of usage.jsonl. A request beyond the limit of single
// requests is kept as a line that only counts in the sums.
type usageLine struct {
	usage.Event
	SumOnly bool `json:"sum_only,omitempty"`
}

// skillLine is the line of usage.jsonl for one used skill. It has no request
// id, so a reader of requests skips it.
type skillLine struct {
	Skill string `json:"skill"`
}

// usageSink receives the OTLP log export of one agent on the loopback
// interface and keeps the filtered requests in the run directory.
type usageSink struct {
	log      *slog.Logger
	path     string
	token    string
	listener net.Listener
	server   *http.Server
	out      *usageLog
}

// usageLog appends the requests of a run to usage.jsonl. It skips a request it
// has seen and keeps the limits of the file. The receiver of an export and the
// event stream of a headless agent write through it.
type usageLog struct {
	totals        usage.Report
	warning, stop int64
	notify        func(int64, bool)
	log           *slog.Logger

	mu     sync.Mutex
	file   *os.File
	closed bool
	lines  int
	events int
	seen   map[string]struct{}
	skills map[string]struct{}
}

// openUsageLog opens usage.jsonl in the run directory for appending.
func openUsageLog(dir string, log *slog.Logger) (*usageLog, error) {
	f, err := os.OpenFile(filepath.Join(dir, usageName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // the directory belongs to the run
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", usageName, err)
	}
	return &usageLog{log: log, file: f, seen: map[string]struct{}{}, skills: map[string]struct{}{}}, nil
}

// watchTokens restores the same run's earlier requests when resuming the
// agent failed or it needed another start. A new run has its own directory.
func (l *usageLog) watchTokens(dir string, warning, stop int64, notify func(int64, bool)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if prior, skills := readUsageInto(dir, l.seen); prior != nil {
		l.lines, l.events = len(l.seen), len(prior.Events)
		prior.Events = nil
		l.totals = *prior
		for _, name := range skills {
			l.skills[name] = struct{}{}
		}
	}
	l.warning, l.stop, l.notify = warning, stop, notify
}

// add appends the requests. A request after close is dropped.
func (l *usageLog) add(events []usage.Event) {
	l.mu.Lock()
	var warning int64
	var stop bool
	defer func() {
		cb := l.notify
		l.mu.Unlock()
		if cb != nil && (warning > 0 || stop) {
			cb(warning, stop)
		}
	}()
	if l.closed {
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, e := range events {
		if _, dup := l.seen[e.RequestID]; dup {
			continue
		}
		if len(l.seen) < usageSeenLimit {
			l.seen[e.RequestID] = struct{}{}
		}
		if l.lines >= usageLineLimit {
			continue
		}
		if l.notify != nil {
			l.totals.Add(e)
			n := l.totals.WeightedTokens()
			if l.warning > 0 && n >= l.warning {
				warning = n
				l.warning = 0
			}
			if l.stop > 0 && n >= l.stop {
				stop = true
				l.stop = 0
			}
		}
		line := usageLine{Event: e, SumOnly: l.events >= usage.MaxEvents}
		if !line.SumOnly {
			l.events++
		}
		l.lines++
		if err := enc.Encode(line); err != nil {
			l.log.Warn("could not encode a request", "error", err.Error())
			return
		}
	}
	if buf.Len() == 0 {
		return
	}
	if _, err := l.file.Write(buf.Bytes()); err != nil {
		l.log.Warn("could not store the requests of a usage export", "error", err.Error())
	}
}

// addSkills appends each new name of a skill once. A name outside the limits
// is left out, and so is one beyond the most a run keeps.
func (l *usageLog) addSkills(names []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, name := range names {
		if _, dup := l.skills[name]; dup || len(l.skills) >= wire.MaxRunSkills || !wire.ValidSkillName(name) {
			continue
		}
		l.skills[name] = struct{}{}
		if err := enc.Encode(skillLine{Skill: name}); err != nil {
			l.log.Warn("could not encode a skill", "error", err.Error())
			return
		}
	}
	if buf.Len() == 0 {
		return
	}
	if _, err := l.file.Write(buf.Bytes()); err != nil {
		l.log.Warn("could not store the skills of a usage export", "error", err.Error())
	}
}

// close ends the log.
func (l *usageLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if err := l.file.Close(); err != nil {
		l.log.Warn("close the usage file", "error", err)
	}
}

// startUsageSink listens on a free loopback port and serves the export. The
// token in the path keeps other processes of the host from sending requests.
func startUsageSink(ctx context.Context, dir string, log *slog.Logger) (*usageSink, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("make a token: %w", err)
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen on the loopback interface: %w", err)
	}
	out, err := openUsageLog(dir, log)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	s := &usageSink{log: log, token: base64.RawURLEncoding.EncodeToString(raw), listener: ln, out: out}
	s.path = "/" + s.token + "/v1/logs"
	s.server = &http.Server{
		Handler:           http.HandlerFunc(s.serve),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() { _ = s.server.Serve(ln) }()
	return s, nil
}

// Endpoint is the URL the agent exports its logs to. It holds the token.
func (s *usageSink) Endpoint() string {
	return "http://" + s.listener.Addr().String() + s.path
}

// Close stops taking exports. A request that is in flight gets grace to end.
func (s *usageSink) Close(ctx context.Context, grace time.Duration) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	if err := s.server.Shutdown(ctx); err != nil {
		_ = s.server.Close()
	}
	s.out.close()
}

func (s *usageSink) serve(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(s.path)) != 1 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := readLimited(r)
	if errors.Is(err, errBodyTooLarge) {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}
	contentType := r.Header.Get("Content-Type")
	if err == nil {
		s.take(contentType, body)
	} else {
		s.log.Warn("could not read a usage export", "error", err.Error())
	}
	// The agent gets the same answer whatever the body held: it neither hangs nor repeats.
	respondEmptyExport(w, contentType)
}

var errBodyTooLarge = errors.New("the body is too large")

// readLimited reads the body, undoes gzip and never reads more than the limit.
func readLimited(r *http.Request) ([]byte, error) {
	var src io.Reader = http.MaxBytesReader(nil, r.Body, usageBodyLimit)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(src)
		if err != nil {
			return nil, errors.New("the body is not gzip")
		}
		src = io.LimitReader(zr, usageBodyLimit+1)
	}
	body, err := io.ReadAll(src)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge), len(body) > usageBodyLimit:
		return nil, errBodyTooLarge
	case err != nil:
		return nil, errors.New("the body could not be read")
	}
	return body, nil
}

// respondEmptyExport answers with an export response that holds nothing.
func respondEmptyExport(w http.ResponseWriter, contentType string) {
	if len(contentType) >= len("application/json") && bytes.EqualFold([]byte(contentType[:len("application/json")]), []byte("application/json")) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

// take decodes an export and appends its requests. A failure is logged
// without the content: the body can hold what the filter must not pass.
func (s *usageSink) take(contentType string, body []byte) {
	res, err := usage.Decode(contentType, body)
	if err != nil {
		s.log.Warn("could not read a usage export", "error", err.Error())
		return
	}
	if res.Skipped > 0 {
		s.log.Warn("skipped requests of a usage export", "count", res.Skipped)
	}
	s.out.add(res.Events)
	s.out.addSkills(res.Skills)
}

// readUsage sums the requests of a run directory and returns the names of the
// used skills, sorted. The sums are nil when the run has no request. A line
// that does not decode is skipped, a request that repeats counts once.
func readUsage(dir string) (*wire.Usage, []string) {
	return readUsageInto(dir, map[string]struct{}{})
}

func readUsageInto(dir string, seen map[string]struct{}) (*wire.Usage, []string) {
	f, err := os.Open(filepath.Join(dir, usageName)) //nolint:gosec // the directory belongs to the run
	if err != nil {
		return nil, nil
	}
	defer func() { _ = f.Close() }()
	rd := bufio.NewReader(f)
	var rep wire.Usage
	var skills []string
	for {
		data, err := rd.ReadBytes('\n')
		if len(data) > 0 {
			var skill skillLine
			if json.Unmarshal(data, &skill) == nil && wire.ValidSkillName(skill.Skill) &&
				len(skills) < wire.MaxRunSkills && !slices.Contains(skills, skill.Skill) {
				skills = append(skills, skill.Skill)
			}
			var line usageLine
			if json.Unmarshal(data, &line) == nil && line.RequestID != "" {
				if _, dup := seen[line.RequestID]; !dup {
					seen[line.RequestID] = struct{}{}
					rep.Add(line.Event)
					if !line.SumOnly && len(rep.Events) < usage.MaxEvents {
						rep.Events = append(rep.Events, line.Event)
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	slices.Sort(skills)
	if rep.Requests == 0 {
		return nil, skills
	}
	return &rep, skills
}

// withoutEvents returns the report without its single requests.
func withoutEvents(u *wire.Usage) *wire.Usage {
	c := *u
	c.Events = nil
	return &c
}
