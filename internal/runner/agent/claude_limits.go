// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// maxStatusLine is the most bytes of a status line file the runner reads.
const maxStatusLine = 1 << 20

// StatusLineSettings is the JSON for the option --settings of Claude Code: it sets a status
// line command. Claude Code runs the command after each answer and hands it a JSON with the
// session on stdin. That JSON is where the program shows the limits of the plan, so the command
// is the runner itself, which keeps the JSON in a file. command is a shell line.
func StatusLineSettings(command string) (string, error) {
	b, err := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command}})
	return string(b), err
}

// Limits reads the last status line JSON of Claude Code. Without one, which is the case until
// a run reported, both main windows are not reported. A reading whose rate_limits lacks a main
// window leaves that window out: the account did not report it.
func (c Claude) Limits(context.Context) []Limit {
	if c.StatusLineFile == "" {
		return nil
	}
	f, err := os.Open(c.StatusLineFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return unavailable(wire.LimitNotReported)
		}
		return unavailable(wire.LimitReadFailed)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Size() > maxStatusLine {
		return unavailable(wire.LimitReadFailed)
	}
	raw := make([]byte, info.Size())
	if _, err := f.ReadAt(raw, 0); err != nil && info.Size() > 0 {
		return unavailable(wire.LimitReadFailed)
	}
	return ParseClaudeStatusLine(raw, info.ModTime(), time.Now())
}

type statusWindow struct {
	UsedPercentage *float64        `json:"used_percentage"`
	ResetsAt       json.RawMessage `json:"resets_at"`
}

// ParseClaudeStatusLine reads the JSON Claude Code hands to a status line command. The limits
// are in rate_limits: five_hour and seven_day, and seven_day_<model> for the weekly limit of one
// model when the plan has it. used_percentage is the share used, resets_at the Unix time in
// seconds. observed is when the JSON was written, now is the time of the reading: a window that
// reset since is not reported, because its value is from before the reset. A JSON without
// rate_limits (absent, null or empty), such as one of an API key or the first line of a session,
// reports both main windows as not reported. When rate_limits holds windows, a main window it lacks
// is left out: the account did not report it, for example an account without a five hour limit.
func ParseClaudeStatusLine(raw []byte, observed, now time.Time) []Limit {
	var doc struct {
		RateLimits json.RawMessage `json:"rate_limits"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return unavailable(wire.LimitReadFailed)
	}
	var limits map[string]statusWindow
	if len(doc.RateLimits) > 0 {
		if err := json.Unmarshal(doc.RateLimits, &limits); err != nil {
			return unavailable(wire.LimitReadFailed)
		}
	}
	if len(limits) == 0 {
		return unavailable(wire.LimitNotReported)
	}
	var out []Limit
	add := func(window string, w statusWindow) {
		l := Limit{Window: window, ObservedAt: at(observed.UTC())}
		reset := parseReset(w.ResetsAt)
		switch {
		case w.UsedPercentage == nil || *w.UsedPercentage < 0:
			l.ObservedAt, l.Unavailable = nil, wire.LimitNotReported
		case reset != nil && !reset.After(now):
			l.ObservedAt, l.Unavailable = nil, wire.LimitNotReported
		default:
			left := leftFromUsed(*w.UsedPercentage)
			l.LeftPercent, l.ResetsAt = &left, reset
		}
		out = append(out, l)
	}
	for _, m := range []struct{ key, window string }{{"five_hour", WindowFiveHour}, {"seven_day", WindowWeek}} {
		if w, ok := limits[m.key]; ok {
			add(m.window, w)
		}
	}
	var models []string
	for key := range limits {
		if name, ok := strings.CutPrefix(key, "seven_day_"); ok && (name == "opus" || name == "sonnet") {
			models = append(models, name)
		}
	}
	sort.Strings(models)
	for _, name := range models {
		add(WindowModel+name, limits["seven_day_"+name])
	}
	return out
}

// parseReset reads resets_at as Unix seconds or as an RFC 3339 time. It returns nil for anything else.
func parseReset(raw json.RawMessage) *time.Time {
	if len(raw) == 0 {
		return nil
	}
	var secs float64
	if err := json.Unmarshal(raw, &secs); err == nil && secs > 0 {
		return at(time.Unix(int64(secs), 0).UTC())
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if t, err := time.Parse(time.RFC3339, text); err == nil {
			return at(t.UTC())
		}
	}
	return nil
}
