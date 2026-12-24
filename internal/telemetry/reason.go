// SPDX-License-Identifier: Elastic-2.0

package telemetry

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var (
	// urlPattern matches a URL: scheme, user, host and the rest.
	urlPattern    = regexp.MustCompile(`(?i)(https?://)(?:[^/?#\s"]*@)?([^/?#\s"]*)([^\s"]*)`)
	quotedPattern = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
)

// The text after these words comes from the answer of the collector.
var answerMarks = []struct{ mark, instead string }{
	{"body:", ""},
	{"partial success:", "the collector rejected a part of the data"},
	{"malformed ", "malformed answer of the collector"},
}

// reason returns the text of an error that is safe to log: no path, user or
// query of a URL, and nothing the collector answered.
func reason(err error) string {
	// The error of a request holds the full URL.
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	text := err.Error()
	for _, m := range answerMarks {
		if before, _, found := strings.Cut(text, m.mark); found {
			text = before + m.instead
		}
	}
	text = urlPattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := urlPattern.FindStringSubmatch(match)
		// A colon right after the URL belongs to the sentence.
		end := ""
		if strings.HasSuffix(match, ":") {
			end = ":"
		}
		return parts[1] + strings.TrimSuffix(parts[2], ":") + end
	})
	text = quotedPattern.ReplaceAllString(text, `"…"`)
	return strings.TrimRight(text, " :(")
}
