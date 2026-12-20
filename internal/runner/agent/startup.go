// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// "Quick safety check ... Is this a project you created or one you trust?" with the options
	// "No, exit" (selected) and "Yes, I trust this folder".
	trustDialog = regexp.MustCompile(`quick safety check.*yes, i trust this folder(?: enter to confirm . esc to cancel)?`)
	// "WARNING: Claude Code running in Bypass Permissions mode" with "No, exit" (selected) and "Yes, I accept".
	bypassDialog = regexp.MustCompile(`bypass permissions mode.*yes, i accept(?: enter to confirm . esc to cancel)?`)
	// A running session shows its banner, the mode line or the interrupt hint.
	working = regexp.MustCompile(`claude code v\d|bypass permissions on|esc to interrupt`)
	// Any selection or confirmation prompt that waits for a key.
	waiting = regexp.MustCompile(`enter to confirm|esc to cancel|\(y/n\)|\[y/n\]`)

	keyDown  = []byte("\x1b[B")
	keyEnter = []byte("\r")
)

// Startup reads the screen of a starting Claude Code session. In both known
// dialogs the selected option is "No, exit", so the answer moves down once and
// confirms with Enter. The dialogs were observed with Claude Code 2.1.345.
func (Claude) Startup(screen []byte) Startup {
	// Only the last rows count: a dialog that is gone can still stand above them.
	rows := lastRows(plainCase(afterLastErase(screen)), screenRows)
	flat := strings.ToLower(strings.Join(strings.Fields(rows), " "))
	// Rows of an older screen can stand above the newest one: what ends last wins.
	end := func(re *regexp.Regexp) int {
		if m := re.FindAllStringIndex(flat, -1); len(m) > 0 {
			return m[len(m)-1][1]
		}
		return -1
	}
	trust, bypass, work, wait := end(trustDialog), end(bypassDialog), end(working), end(waiting)
	newest := max(trust, bypass, work, wait)
	switch {
	case newest < 0:
	case newest == work:
		return Startup{Working: true}
	case newest == trust:
		return Startup{Dialog: "workspace trust", Keys: dialogKeys()}
	case newest == bypass:
		return Startup{Dialog: "bypass permissions", Keys: dialogKeys()}
	default:
		return Startup{Blocked: firstPromptLine(rows)}
	}
	return Startup{}
}

// MaxScreenSize is the most bytes of a stored screen.
const MaxScreenSize = 4 << 10

// Screen returns the plain text of the last rows of the output: what a person sees at the end,
// without control sequences, cut to MaxScreenSize bytes on a character boundary.
func Screen(raw []byte) string {
	text := lastRows(plainCase(afterLastErase(raw)), screenRows)
	if len(text) <= MaxScreenSize {
		return text
	}
	// The end of the screen is what counts: keep the last bytes, from a character start.
	text = text[len(text)-MaxScreenSize:]
	for len(text) > 0 && !utf8.RuneStart(text[0]) {
		text = text[1:]
	}
	return text
}

func dialogKeys() []KeyStep {
	return []KeyStep{{Keys: keyDown, Pause: 300 * time.Millisecond}, {Keys: keyEnter}}
}

// erased matches an erase of the screen or of the part below the cursor, and a run of
// erased lines: the way a dialog leaves the screen without new text.
var erased = regexp.MustCompile(`\x1b\[[0-3]?J|(?:\x1b\[2K(?:\x1b\[1A)?){3,}`)

// afterLastErase returns the output after the last erase. An erased dialog is gone from the
// screen even when no text replaced it yet. Which sequence the CLI uses to erase a dialog was
// not observed; the settle time of an answered dialog is the second guard.
func afterLastErase(raw []byte) []byte {
	if m := erased.FindAllIndex(raw, -1); len(m) > 0 {
		return raw[m[len(m)-1][1]:]
	}
	return raw
}

// screenRows is how many of the last lines of the output the detection reads.
const screenRows = 15

// lastRows returns the last n lines that hold text.
func lastRows(text string, n int) string {
	var rows []string
	for _, line := range lineBreak.Split(text, -1) {
		if strings.TrimSpace(line) != "" {
			rows = append(rows, line)
		}
	}
	if len(rows) > n {
		rows = rows[len(rows)-n:]
	}
	return strings.Join(rows, "\n")
}

// firstPromptLine returns the first line of the prompt that is not a rule or a mark.
func firstPromptLine(text string) string {
	for _, line := range lineBreak.Split(text, -1) {
		line = strings.TrimSpace(line)
		if strings.Trim(line, "─━═-_ ") == "" || len(line) < 3 {
			continue
		}
		if len(line) > 200 {
			line = line[:200]
		}
		return line
	}
	return "an unknown prompt"
}
