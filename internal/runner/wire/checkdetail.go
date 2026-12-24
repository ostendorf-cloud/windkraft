// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"cmp"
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
	// CheckDetailRemovedV08 is the wording of v0.8.0 runners. No dot follows
	// the reason.
	CheckDetailRemovedV08 = "the merge queue removed the pull request: "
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

// MaxCheckNames limits the red checks and the repeated checks taken from one
// detail.
const MaxCheckNames = 100

// detailMarkers are the texts that begin an event of a detail.
var detailMarkers = []string{
	CheckDetailFailed, CheckDetailConflict, CheckDetailRemoved, CheckDetailRemovedV08,
	CheckDetailPassedOnRepeat, CheckDetailAlsoPassed,
}

// DefuseCheckDetail returns text that ParseCheckDetail reads no marker in, for
// text from a repository that goes into a detail. It replaces the first space of
// a marker with a no-break space.
func DefuseCheckDetail(text string) string {
	for _, m := range detailMarkers {
		text = strings.ReplaceAll(text, m, strings.Replace(m, " ", "\u00a0", 1))
	}
	return text
}

// ParseCheckDetail reads the detail of a finished check. A detail can hold
// several events, one after the other: the last marker decides the reason.
//
// Names of checks come from the repository, so a detail is read in one pass: what
// a marker says ends at its line or at the next marker.
func ParseCheckDetail(detail string) CheckDetail {
	out := CheckDetail{Reason: CheckReasonOther}
	red, repeated := nameSet{}, nameSet{}
	marks := markersOf(detail)
	for i, m := range marks {
		end := len(detail)
		if i+1 < len(marks) {
			end = marks[i+1].pos
		}
		rest, _, _ := strings.Cut(detail[m.pos+len(m.text):end], "\n")
		switch m.text {
		case CheckDetailFailed:
			out.Reason = CheckReasonRed
			for _, suffix := range []string{CheckDetailRepeatedOnce, CheckDetailNotRepeated, CheckDetailRepeatUnknown} {
				rest, _, _ = strings.Cut(rest, suffix)
			}
			for _, name := range checkNames(rest) {
				if i := strings.LastIndex(name, CheckDetailAlsoRed); i >= 0 && strings.HasSuffix(name, ")") {
					name = name[:i]
				}
				red.add(name)
			}
		case CheckDetailConflict:
			out.Reason = CheckReasonConflict
		case CheckDetailRemoved, CheckDetailRemovedV08:
			reason, _, _ := strings.Cut(rest, ".")
			switch strings.ToLower(strings.TrimSpace(reason)) {
			case "merge_conflict":
				out.Reason = CheckReasonConflict
			case "failed_checks":
				out.Reason = CheckReasonRed
			default:
				out.Reason = CheckReasonOther
			}
		case CheckDetailPassedOnRepeat, CheckDetailAlsoPassed:
			// The merge puts its own words after the list, on the same line.
			rest, _, _ = strings.Cut(rest, ". pull request ")
			for _, name := range checkNames(strings.TrimSuffix(strings.TrimSpace(rest), ".")) {
				repeated.add(name)
			}
		}
	}
	out.Red, out.Repeated = red.names, repeated.names
	return out
}

type detailMark struct {
	pos  int
	text string
}

// markersOf finds the markers of a detail, in the order they appear.
func markersOf(detail string) []detailMark {
	var marks []detailMark
	for _, text := range detailMarkers {
		for from := 0; ; {
			i := strings.Index(detail[from:], text)
			if i < 0 {
				break
			}
			marks = append(marks, detailMark{pos: from + i, text: text})
			from += i + len(text)
		}
	}
	slices.SortFunc(marks, func(a, b detailMark) int { return cmp.Compare(a.pos, b.pos) })
	// Two markers can share a space, as in a check named like a marker behind
	// "Checks failed: ". The one that begins inside another is none.
	end := 0
	return slices.DeleteFunc(marks, func(m detailMark) bool {
		if m.pos < end {
			return true
		}
		end = m.pos + len(m.text)
		return false
	})
}

// nameSet keeps the first of each name, up to MaxCheckNames.
type nameSet struct {
	names []string
	seen  map[string]bool
}

func (s *nameSet) add(name string) {
	if len(s.names) >= MaxCheckNames || s.seen[name] {
		return
	}
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	s.seen[name] = true
	s.names = append(s.names, name)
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
