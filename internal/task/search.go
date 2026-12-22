// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// search is the parameter `q` of a request as the queries read it. The queries
// lower the patterns themselves, with the function that lowered the stored text.
type search struct {
	// words are one LIKE pattern per word: every one of them must match.
	words []string
	// longest is the pattern of the longest word and rest are the others. The
	// longest goes to the trigram index on its own.
	longest string
	rest    []string
	// number is the task number when the whole text is one, else nil.
	number *int64
}

// likeEscaper makes the characters LIKE reads ordinary ones.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// parseSearch reads `q`. No text and a blank text are no search: nil.
func parseSearch(q *string) (*search, error) {
	if q == nil {
		return nil, nil
	}
	// PostgreSQL refuses a NUL byte and invalid UTF-8 in text.
	if strings.ContainsRune(*q, 0) || !utf8.ValidString(*q) {
		return nil, problem.Invalid(problem.Field("q", gen.InvalidFormat))
	}
	words := strings.Fields(*q)
	if len(words) == 0 {
		return nil, nil
	}
	s := &search{rest: []string{}}
	if len(words) == 1 {
		if digits := strings.TrimPrefix(words[0], "#"); isDigits(digits) {
			// The digits are searched as text too, without the sign of a number.
			words[0] = digits
			// A number too large for a task is only text.
			if n, err := strconv.ParseInt(digits, 10, 64); err == nil {
				s.number = &n
			}
		}
	}
	longest := 0
	for i, w := range words {
		if utf8.RuneCountInString(w) > utf8.RuneCountInString(words[longest]) {
			longest = i
		}
		s.words = append(s.words, "%"+likeEscaper.Replace(w)+"%")
	}
	s.longest = s.words[longest]
	s.rest = append(append(s.rest, s.words[:longest]...), s.words[longest+1:]...)
	return s, nil
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
