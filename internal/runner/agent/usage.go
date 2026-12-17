// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	cursorForward = regexp.MustCompile(`\x1b\[[0-9]*C`)
	ansiSequence  = regexp.MustCompile(`\x1b\[[0-9;?<=>]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Za-z0-9]|\x1b[=>78]`)
	spaces        = regexp.MustCompile(`[\s\x00-\x1f]+`)

	limitPhrases = regexp.MustCompile(
		`usage limit reached|` +
			`(?:5-hour|five-hour|session|weekly|opus|sonnet|usage) limit reached|` +
			`limit reached [∙·•|-] resets|` +
			`you(?:'|’)ve (?:hit|reached) your (?:[a-z0-9-]+ )*limit|` +
			`you(?:'|’)re out of (?:extra )?usage`)
	epochPattern = regexp.MustCompile(`limit reached\|(\d{9,11})\b`)
	resetPattern = regexp.MustCompile(`resets?(?: at)? (\d{1,2})(?::(\d{2}))? ?(am|pm)(?: \(([a-z_]+(?:/[a-z_+-]+){0,2}|utc)\))?`)
)

// tailWindow is how much of the output the detector reads.
const tailWindow = 2048

// DetectUsageLimit decides from the last bytes of the terminal output whether
// the agent stopped at a usage limit, and reads the reset time when the output
// names one. It is best effort: it matches the phrases the Claude Code CLI has
// used so far and returns false for everything else. A false negative leaves a
// failed run, a false positive pauses the account until the reset time.
func DetectUsageLimit(tail []byte, now time.Time) UsageLimit {
	if len(tail) > 16*tailWindow {
		tail = tail[len(tail)-16*tailWindow:]
	}
	text := plain(tail)
	if len(text) > tailWindow {
		text = text[len(text)-tailWindow:]
	}
	loc := limitPhrases.FindStringIndex(text)
	if loc == nil {
		return UsageLimit{}
	}
	result := UsageLimit{Hit: true}
	// The reset time stands after the phrase, in the same message.
	rest := text[loc[0]:]
	if m := epochPattern.FindStringSubmatch(rest); m != nil {
		if sec, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			t := time.Unix(sec, 0).UTC()
			result.Until = &t
			return result
		}
	}
	if m := resetPattern.FindStringSubmatch(rest); m != nil {
		if t, ok := nextClock(m[1], m[2], m[3], m[4], now); ok {
			result.Until = &t
		}
	}
	return result
}

// plain removes terminal control sequences and folds white space.
func plain(raw []byte) string {
	s := cursorForward.ReplaceAllString(string(raw), " ")
	s = ansiSequence.ReplaceAllString(s, "")
	s = spaces.ReplaceAllString(s, " ")
	return strings.ToLower(s)
}

// nextClock returns the next time after now at which the wall clock in the zone shows the given time.
func nextClock(hourText, minuteText, meridiem, zone string, now time.Time) (time.Time, bool) {
	hour, err := strconv.Atoi(hourText)
	if err != nil || hour < 1 || hour > 12 {
		return time.Time{}, false
	}
	minute := 0
	if minuteText != "" {
		if minute, err = strconv.Atoi(minuteText); err != nil || minute > 59 {
			return time.Time{}, false
		}
	}
	hour %= 12
	if meridiem == "pm" {
		hour += 12
	}
	loc := now.Location()
	if zone != "" {
		if zone == "utc" {
			loc = time.UTC
		} else if l, err := time.LoadLocation(canonicalZone(zone)); err == nil {
			loc = l
		}
	}
	local := now.In(loc)
	t := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t.UTC(), true
}

// canonicalZone restores the capital letters of an IANA name, for example europe/berlin.
func canonicalZone(lower string) string {
	parts := strings.Split(lower, "/")
	for i, p := range parts {
		words := strings.Split(p, "_")
		for j, w := range words {
			if w != "" {
				words[j] = strings.ToUpper(w[:1]) + w[1:]
			}
		}
		parts[i] = strings.Join(words, "_")
	}
	return strings.Join(parts, "/")
}
