// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// tailWindow is how much of the end of the output the detector reads.
	tailWindow = 600

	phrase = `(?:claude (?:ai )?usage limit reached|(?:5-hour|five-hour|session|weekly|opus|sonnet) limit reached|` +
		`you(?:'|’)ve (?:hit|reached) your (?:[a-z0-9-]+ )*limit)`
	resetPart = `(?:your limit will )?resets?(?: at)? (?:[a-z]{3,9} \d{1,2},? )?(\d{1,2})(?::(\d{2}))? ?(am|pm)` +
		`(?: \(([a-z_]+(?:/[a-z_+-]+){0,2}|utc)\))?`
	// The glyphs the CLI puts before a message are not all known. A real limit screen
	// was not observed, so the prefix allows box bars, bullets and spinner glyphs but
	// not the markers of a diff, a quote or a list: + - > # *.
	linePrefix = `^[\s│┃╭╰●⏺⎿✻✽✶✳✢·•⚠✗✘❯▎▐!]*`
	lineSuffix = `[\s.]*[│┃]?\s*$`
)

var (
	cursorForward = regexp.MustCompile(`\x1b\[[0-9]*[CG]`)
	ansiSequence  = regexp.MustCompile(`\x1b\[[0-9;?<=>]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Za-z0-9]|\x1b[=>78]`)
	lineBreak     = regexp.MustCompile(`\r\n|\r|\n`)
	spaces        = regexp.MustCompile(`[ \t\x00-\x08\x0b\x0c\x0e-\x1f]+`)

	// A whole line: the phrase together with its reset part. A line that only
	// mentions the phrase, or quotes it behind other text, does not match.
	resetLine = regexp.MustCompile(linePrefix + phrase + ` ?(?:[∙·•|:.-] ?)*` + resetPart + lineSuffix)
	epochLine = regexp.MustCompile(linePrefix + `claude (?:ai )?usage limit reached\|(\d{9,11})` + lineSuffix)
)

// DetectUsageLimit decides from the last bytes of the terminal output whether
// the agent stopped at a usage limit, and reads the reset time. It is best
// effort: it matches the full lines the Claude Code CLI has printed so far, the
// phrase together with its reset part or the form "limit reached|<epoch>", and
// only in the last few hundred characters. A line that merely contains the
// phrase, for example in a diff or a quoted question, does not count. A false
// negative leaves a failed run, a false positive pauses an account until the
// reset time.
func DetectUsageLimit(tail []byte, now time.Time) UsageLimit {
	if len(tail) > 4*tailWindow {
		tail = tail[len(tail)-4*tailWindow:]
	}
	text := plain(tail)
	if len(text) > tailWindow {
		text = text[len(text)-tailWindow:]
	}
	for _, line := range lineBreak.Split(text, -1) {
		if m := epochLine.FindStringSubmatch(line); m != nil {
			result := UsageLimit{Hit: true}
			if sec, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				t := time.Unix(sec, 0).UTC()
				result.Until = &t
			}
			return result
		}
		if m := resetLine.FindStringSubmatch(line); m != nil {
			result := UsageLimit{Hit: true}
			if t, ok := nextClock(m[1], m[2], m[3], m[4], now); ok {
				result.Until = &t
			}
			return result
		}
	}
	return UsageLimit{}
}

// plain removes terminal control sequences and folds white space.
func plain(raw []byte) string { return strings.ToLower(plainCase(raw)) }

// plainCase removes the control sequences and keeps the case. A cursor move to a column
// or forward counts as a space: the CLI draws words that way.
func plainCase(raw []byte) string {
	s := cursorForward.ReplaceAllString(string(raw), " ")
	s = ansiSequence.ReplaceAllString(s, "")
	return spaces.ReplaceAllString(s, " ")
}

// LastLines returns the last n lines of terminal output that hold text, without
// the control sequences of the terminal.
func LastLines(raw []byte, n int) string {
	return lastRows(plainCase(positionedText(raw)), n)
}

// absoluteMove is "ESC [ row ; column H", the cursor move Codex puts before every run of text.
var absoluteMove = regexp.MustCompile(`\x1b\[(\d+);(\d+)H`)

// positionedText replaces each absolute cursor move by a line break when the
// row changes and by a space when it stays in the row.
func positionedText(raw []byte) []byte {
	last := -1
	return absoluteMove.ReplaceAllFunc(raw, func(m []byte) []byte {
		row, _ := strconv.Atoi(string(absoluteMove.FindSubmatch(m)[1]))
		defer func() { last = row }()
		if row == last {
			return []byte(" ")
		}
		return []byte("\r\n")
	})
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
