// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// HoursHelp says how a window of the hours of a runner is written.
const HoursHelp = `a window as "<days> <from>-<to>", for example "mon-fri 18:00-23:00" or "sat,sun 00:00-00:00"`

// weekDays are the weekdays in the order a week is written in.
var weekDays = []gen.RunnerHoursDay{gen.Mon, gen.Tue, gen.Wed, gen.Thu, gen.Fri, gen.Sat, gen.Sun}

// ParseWindow reads one window such as "mon-fri,sun 18:00-23:00". A range of days may run over
// Sunday. The server checks the times.
func ParseWindow(s string) (gen.RunnerHoursWindow, error) {
	bad := func() (gen.RunnerHoursWindow, error) {
		return gen.RunnerHoursWindow{}, fmt.Errorf("the hours %q are not %s", s, HoursHelp)
	}
	parts := strings.Fields(strings.ToLower(s))
	if len(parts) != 2 {
		return bad()
	}
	from, to, ok := strings.Cut(parts[1], "-")
	if !ok || from == "" || to == "" {
		return bad()
	}
	w := gen.RunnerHoursWindow{From: from, To: to}
	for _, item := range strings.Split(parts[0], ",") {
		first, last, isRange := strings.Cut(item, "-")
		if !isRange {
			last = first
		}
		i, j := slices.Index(weekDays, gen.RunnerHoursDay(first)), slices.Index(weekDays, gen.RunnerHoursDay(last))
		if i < 0 || j < 0 {
			return bad()
		}
		for ; ; i = (i + 1) % len(weekDays) {
			if !slices.Contains(w.Days, weekDays[i]) {
				w.Days = append(w.Days, weekDays[i])
			}
			if i == j {
				break
			}
		}
	}
	return w, nil
}

// ParseHours reads the windows and the time zone of the hours of a runner.
func ParseHours(windows []string, timeZone string) (gen.RunnerHours, error) {
	if strings.TrimSpace(timeZone) == "" {
		return gen.RunnerHours{}, errors.New("hours need a time zone, for example Europe/Berlin")
	}
	out := gen.RunnerHours{TimeZone: strings.TrimSpace(timeZone)}
	for _, s := range windows {
		w, err := ParseWindow(s)
		if err != nil {
			return gen.RunnerHours{}, err
		}
		out.Windows = append(out.Windows, w)
	}
	if len(out.Windows) == 0 {
		return gen.RunnerHours{}, errors.New("hours need at least one window")
	}
	return out, nil
}

// WriteHours puts the hours into a write of a runner. Nil removes them.
func WriteHours(w *gen.RunnerWrite, h *gen.RunnerHours) error {
	raw, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("encode the hours: %w", err)
	}
	w.Hours = raw
	return nil
}

// WindowText writes a window the way ParseWindow reads it. Three or more days in a row are a range.
func WindowText(w gen.RunnerHoursWindow) string {
	var days []string
	for i := 0; i < len(weekDays); i++ {
		if !slices.Contains(w.Days, weekDays[i]) {
			continue
		}
		j := i
		for j+1 < len(weekDays) && slices.Contains(w.Days, weekDays[j+1]) {
			j++
		}
		if j-i >= 2 {
			days = append(days, string(weekDays[i])+"-"+string(weekDays[j]))
			i = j
			continue
		}
		days = append(days, string(weekDays[i]))
	}
	return strings.Join(days, ",") + " " + w.From + "-" + w.To
}

// HoursText writes the hours of a runner in one line, or "always" without hours.
func HoursText(h *gen.RunnerHours) string {
	if h == nil {
		return "always"
	}
	windows := make([]string, len(h.Windows))
	for i, w := range h.Windows {
		windows[i] = WindowText(w)
	}
	return strings.Join(windows, "; ") + " (" + h.TimeZone + ")"
}

// OutsideHours tells whether an enabled runner takes no work because of its hours. A pause by a
// person comes first.
func OutsideHours(r gen.Runner) bool {
	return r.Enabled && r.OutsideHoursUntil != nil
}
