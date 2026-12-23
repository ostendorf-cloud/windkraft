// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"slices"
	"strings"
)

// The texts of a check detail that carry meaning. The runner builds its details
// from them and ParseCheckDetail reads them, also out of details stored long
// ago. So a text never changes: a new wording is a new constant beside the old.
const (
	// CheckDetailFailed begins the list of the red checks.
	CheckDetailFailed = "Checks failed: "
	// CheckDetailAlsoRed begins the note of a red check that is red on the base
	// branch too. It ends with ")".
	CheckDetailAlsoRed = " (also red on "
	// The sentences that can follow the list of the red checks.
	CheckDetailRepeatedOnce  = ". They were repeated once for this commit."
	CheckDetailNotRepeated   = ". Not repeated: "
	CheckDetailRepeatUnknown = ". The result of the repeat could not be read: "
	// CheckDetailPassedOnRepeat begins the text of checks that pass on their
	// repeat, when no check is red.
	CheckDetailPassedOnRepeat = "Failed first and passed on the repeat: "
	// CheckDetailAlsoPassed names the checks that passed on the repeat next to
	// red ones.
	CheckDetailAlsoPassed = " Passed on the repeat: " //nolint:gosec // a text of a check detail, no password
	// CheckDetailConflict says the pull request cannot be merged as it is.
	CheckDetailConflict = "The pull request conflicts with its base branch"
	// CheckDetailRemoved begins the line of a removal from the merge queue. The
	// reason of GitHub and a dot follow.
	CheckDetailRemoved = "The merge queue removed the pull request: "
)

// The reasons a check detail names.
const (
	CheckReasonRed      = "red_check"
	CheckReasonConflict = "conflict"
	CheckReasonOther    = "other"
)

// CheckDetail is what the detail of a finished check says.
type CheckDetail struct {
	// Reason is why the check failed, as the newest event of the detail says.
	// It is CheckReasonOther for a text that names no other.
	Reason string
	// Red are the checks named as red, Repeated those that failed first and
	// passed on the repeat. Each name comes once.
	Red, Repeated []string
}

// ParseCheckDetail reads the detail of a finished check. A detail can hold
// several events, one after the other: the last marker decides the reason.
func ParseCheckDetail(detail string) CheckDetail {
	out := CheckDetail{Reason: CheckReasonOther}
	last := -1
	at := func(pos int, reason string) {
		if pos > last {
			last, out.Reason = pos, reason
		}
	}
	each := func(marker string, fn func(pos int, rest string)) {
		for from := 0; ; {
			i := strings.Index(detail[from:], marker)
			if i < 0 {
				return
			}
			pos := from + i
			from = pos + len(marker)
			rest, _, _ := strings.Cut(detail[from:], "\n")
			fn(pos, rest)
		}
	}
	each(CheckDetailFailed, func(pos int, rest string) {
		at(pos, CheckReasonRed)
		for _, suffix := range []string{CheckDetailRepeatedOnce, CheckDetailNotRepeated, CheckDetailRepeatUnknown} {
			rest, _, _ = strings.Cut(rest, suffix)
		}
		for _, name := range checkNames(rest) {
			if i := strings.LastIndex(name, CheckDetailAlsoRed); i >= 0 && strings.HasSuffix(name, ")") {
				name = name[:i]
			}
			out.Red = append(out.Red, name)
		}
	})
	each(CheckDetailConflict, func(pos int, _ string) { at(pos, CheckReasonConflict) })
	each(CheckDetailRemoved, func(pos int, rest string) {
		reason, _, _ := strings.Cut(rest, ".")
		switch strings.ToLower(reason) {
		case "merge_conflict":
			at(pos, CheckReasonConflict)
		case "failed_checks":
			at(pos, CheckReasonRed)
		default:
			at(pos, CheckReasonOther)
		}
	})
	for _, marker := range []string{CheckDetailPassedOnRepeat, CheckDetailAlsoPassed} {
		each(marker, func(_ int, rest string) {
			// The merge puts its own words after the list, on the same line.
			for _, next := range []string{". pull request ", ". " + CheckDetailRemoved} {
				rest, _, _ = strings.Cut(rest, next)
			}
			out.Repeated = append(out.Repeated, checkNames(strings.TrimSuffix(rest, "."))...)
		})
	}
	out.Red, out.Repeated = unique(out.Red), unique(out.Repeated)
	return out
}

// checkNames splits a list of check names at the commas outside parentheses:
// GitHub names a job of a matrix "test (ubuntu, 1.22)".
func checkNames(list string) []string {
	var names []string
	depth, start := 0, 0
	add := func(end int) {
		if name := strings.TrimSpace(list[start:end]); name != "" {
			names = append(names, name)
		}
	}
	for i, r := range list {
		switch r {
		case '(':
			depth++
		case ')':
			depth = max(depth-1, 0)
		case ',':
			if depth == 0 {
				add(i)
				start = i + 1
			}
		}
	}
	add(len(list))
	return names
}

// unique keeps the first of each name.
func unique(names []string) []string {
	var out []string
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}
