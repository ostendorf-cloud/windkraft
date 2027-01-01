// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"regexp"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/textcut"
)

var (
	// "Quick safety check ... Is this a project you created or one you trust?" with the options
	// "No, exit" (selected) and "Yes, I trust this folder". Since 2.1.353 the question is "Trust
	// this folder?". A worktree of a bare repository gets "Trust every worktree listed in this
	// folder, now or later?" with "Yes, trust every listed worktree".
	trustDialog = regexp.MustCompile(`(?:(?:quick safety check|trust this folder\?).*yes, i trust this folder|trust every worktree listed in this folder.*yes, trust every listed worktree)(?: enter to confirm . esc to cancel)?`)
	// "WARNING: Claude Code running in Bypass Permissions mode" with "No, exit" (selected) and "Yes, I accept".
	bypassDialog = regexp.MustCompile(`bypass permissions mode.*yes, i accept(?: enter to confirm . esc to cancel)?`)
	// "Adding a new directory: <path> This session hasn't worked here before. ..." with the
	// options "No, exit" (selected) and "Yes, add it". Claude Code asks once for every
	// directory of --add-dir it does not know, in every session. The path is the first group:
	// a long path wraps, so it runs up to the sentence that follows it.
	// A directory inside a git repository adds "This directory is part of the repository at
	// <path>. Trusting it trusts that whole repository, including its other worktrees and
	// subdirectories." between the path and that sentence.
	addDirDialog = regexp.MustCompile(`adding a new directory: (.+?) this (?:directory is part of the repository at|session hasn't worked here before).*?yes, add it(?: enter to confirm . esc to cancel)?`)
	// The first-start theme picker: "Let's get started. Choose the text style that looks best
	// with your terminal". "Auto (match terminal)" is preselected. 2.1.354 ends it with "enter to
	// continue", which is not one of the confirm hints of waiting.
	themeDialog = regexp.MustCompile(`let's get started.*choose the text style`)
	// The login screens: "Select login method" of a fresh config, and the footer of a session
	// without a login ("Not logged in . Please run /login", the dot stands for a middle dot).
	loginPrompt = regexp.MustCompile(`select login method|not logged in . (?:please )?run /login`)
	// A running session shows its banner, the mode line or the interrupt hint. The onboarding
	// line "Welcome to Claude Code v..." is not a banner: see endWorking.
	working = regexp.MustCompile(`claude code v\d|bypass permissions on|esc to interrupt`)
	// Any selection or confirmation prompt that waits for a key.
	waiting = regexp.MustCompile(`enter to confirm|esc to cancel|\(y/n\)|\[y/n\]`)

	keyDown  = []byte("\x1b[B")
	keyEnter = []byte("\r")
)

// Startup reads the screen of a starting Claude Code session. It knows five screens. In the
// trust, the bypass and the add directory dialog the selected option is "No, exit", so the answer moves down once
// and confirms with Enter. The theme picker of the first start is answered with Enter: "Auto"
// is preselected. The login screens are blocked: a login is never automated. The screens were
// observed with Claude Code 2.1.345, the newer trust dialogs with 2.1.354.
func (Claude) Startup(screen []byte) Startup {
	// Only the last rows count: a dialog that is gone can still stand above them.
	text := plainCase(afterLastErase(screen))
	rows := lastRows(text, screenRows)
	flat := flatten(rows)
	// Rows of an older screen can stand above the newest one: what ends last wins.
	end := func(re *regexp.Regexp) int {
		if m := re.FindAllStringIndex(flat, -1); len(m) > 0 {
			return m[len(m)-1][1]
		}
		return -1
	}
	trust, bypass, login, wait := end(trustDialog), end(bypassDialog), end(loginPrompt), end(waiting)
	// The dialog of a second directory looks like the one of the first, so its name carries
	// the path: the watch answers each dialog name once.
	// The theme picker and the add directory dialog are taller than the other screens. The
	// theme question stands above the list of themes. The add directory dialog of a directory
	// that belongs to a git repository has two more sentences and long paths that wrap, so its
	// first line can stand above the last rows: on the runner hosts it did, and the dialog
	// read as an unknown prompt.
	tall := flatten(lastRows(text, themeRows))
	addDir, addDirPath := -1, ""
	if m := addDirDialog.FindAllStringSubmatchIndex(tall, -1); len(m) > 0 {
		last := m[len(m)-1]
		// The last rows are the end of the taller text: shift the position to the one in flat.
		addDir, addDirPath = max(last[1]-(len(tall)-len(flat)), 0), tall[last[2]:last[3]]
	}
	theme := -1
	if m := themeDialog.FindAllStringIndex(tall, -1); len(m) > 0 {
		// The last rows are the end of the taller text: shift the position to the one in flat.
		theme = max(m[len(m)-1][1]-(len(tall)-len(flat)), 0)
	}
	work := endWorking(flat)
	newest := max(trust, bypass, addDir, theme, login, work, wait)
	switch {
	case newest < 0:
	case newest == work:
		return Startup{Working: true}
	case newest == login:
		return Startup{Blocked: "Claude Code is not logged in: log in once as the user of the runner"}
	case newest == theme:
		return Startup{Dialog: "theme", Keys: enterKeys()}
	case newest == trust:
		return Startup{Dialog: "workspace trust", Keys: dialogKeys()}
	case newest == bypass:
		return Startup{Dialog: "bypass permissions", Keys: dialogKeys()}
	// The hint below this dialog was not observed in full, so a confirm hint that ends after
	// the match does not turn the known dialog into an unknown prompt.
	case addDir >= 0 && addDir >= max(trust, bypass, theme, login, work):
		return Startup{Dialog: "add directory " + addDirPath, Keys: dialogKeys()}
	default:
		return Startup{Blocked: firstPromptLine(rows)}
	}
	return Startup{}
}

// endWorking returns where the last sign of a running session ends, -1 when there is none.
// A banner that "welcome to " directly precedes is the onboarding line, not a session.
func endWorking(flat string) int {
	end := -1
	for _, m := range working.FindAllStringIndex(flat, -1) {
		if strings.HasSuffix(flat[:m[0]], "welcome to ") {
			continue
		}
		end = m[1]
	}
	return end
}

func flatten(rows string) string {
	return strings.ToLower(strings.Join(strings.Fields(rows), " "))
}

func enterKeys() []KeyStep {
	return []KeyStep{{Keys: keyEnter}}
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

// themeRows is how many of the last lines the detection reads for the theme picker.
const themeRows = 40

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
		return textcut.Prefix(line, 200)
	}
	return "an unknown prompt"
}
