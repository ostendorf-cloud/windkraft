// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"regexp"
	"strings"
	"time"
)

var (
	// "Quick safety check ... Is this a project you created or one you trust?" with the options
	// "No, exit" (selected) and "Yes, I trust this folder".
	trustDialog = regexp.MustCompile(`quick safety check.*yes, i trust this folder`)
	// "WARNING: Claude Code running in Bypass Permissions mode" with "No, exit" (selected) and "Yes, I accept".
	bypassDialog = regexp.MustCompile(`bypass permissions mode.*yes, i accept`)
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
	flat := strings.Join(strings.Fields(plain(screen)), " ")
	switch {
	case working.MatchString(flat):
		return Startup{Working: true}
	case trustDialog.MatchString(flat):
		return Startup{Dialog: "workspace trust", Keys: []KeyStep{{Keys: keyDown, Pause: 300 * time.Millisecond}, {Keys: keyEnter}}}
	case bypassDialog.MatchString(flat):
		return Startup{Dialog: "bypass permissions", Keys: []KeyStep{{Keys: keyDown, Pause: 300 * time.Millisecond}, {Keys: keyEnter}}}
	case waiting.MatchString(flat):
		return Startup{Blocked: firstPromptLine(plainCase(screen))}
	}
	return Startup{}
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
