// SPDX-License-Identifier: Elastic-2.0

// Package secrets finds secrets in a text and replaces them. It knows two
// things: values the runner holds, each with its source, and the shapes of the
// usual tokens.
//
// It is a safety net and no boundary: an encoded or changed value passes.
package secrets

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// Source says where a secret comes from.
type Source string

// The sources, from the one that names the login best to the one that names it worst.
const (
	GitHubLogin Source = "github_login"
	RunnerToken Source = "runner_token"
	RunToken    Source = "run_token"
	Variable    Source = "variable"
	Pattern     Source = "pattern"
)

var rank = map[Source]int{GitHubLogin: 0, RunnerToken: 1, RunToken: 2, Variable: 3, Pattern: 4}

// Known is a value the runner holds.
type Known struct {
	Value  string
	Source Source
	// Name is the name of the variable of a Variable, and empty otherwise.
	Name string
}

// Match is one secret that was found. It never holds the value.
type Match struct {
	Source Source
	// Name is the variable or the kind of token of a pattern. It is empty for
	// the logins the source names already.
	Name string
}

// Kind names the secret for a person, as the marker does.
func (m Match) Kind() string {
	switch m.Source {
	case GitHubLogin:
		return "GitHub login"
	case RunnerToken:
		return "runner token"
	case RunToken:
		return "run token"
	case Variable, Pattern:
		return m.Name
	default:
		return m.Name
	}
}

// Marker is what stands in the place of the secret. It has no quote and no
// backslash, so JSON around it stays valid.
func (m Match) Marker() string { return "[secret removed: " + m.Kind() + "]" }

// minValue is the shortest value that is searched: a shorter one would match
// ordinary words.
const minValue = 12

// secretWords are the words that mark the name of a variable as secret.
var secretWords = []string{"TOKEN", "KEY", "SECRET", "PASSWORD", "CREDENTIALS"}

// SecretName tells whether a word of the name of a variable, between
// underscores, says that its value is a secret.
func SecretName(name string) bool {
	for _, word := range strings.Split(strings.ToUpper(name), "_") {
		if slices.Contains(secretWords, word) {
			return true
		}
	}
	return false
}

// FromEnviron returns the values of the variables whose names look secret.
func FromEnviron(environ []string) []Known {
	var out []Known
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if ok && SecretName(name) && validName(name) {
			out = append(out, Known{Value: value, Source: Variable, Name: name})
		}
	}
	return out
}

func validName(name string) bool {
	for _, c := range []byte(name) {
		if !isWord(c) {
			return false
		}
	}
	return name != ""
}

func isPath(v string) bool {
	for _, p := range []string{"/", "~/", "./", "../"} {
		if strings.HasPrefix(v, p) {
			return true
		}
	}
	return len(v) > 2 && v[1] == ':' && (v[2] == '\\' || v[2] == '/')
}

type value struct {
	bytes []byte
	match Match
}

// Set is what is searched for. It does not change after NewSet and is safe for
// concurrent use. A nil Set searches the patterns only.
type Set struct {
	values []value
}

// NewSet takes the known values. Values that are too short or a path are left
// out. A value of two sources keeps the better one. The form a value has inside
// JSON and behind a terminal is known too.
func NewSet(known []Known) *Set {
	sorted := slices.Clone(known)
	slices.SortStableFunc(sorted, func(a, b Known) int { return rank[a.Source] - rank[b.Source] })
	s := &Set{}
	seen := map[string]bool{}
	for _, k := range sorted {
		v := strings.TrimSpace(k.Value)
		if len(v) < minValue || isPath(v) {
			continue
		}
		for _, form := range forms(v) {
			if !seen[form] {
				seen[form] = true
				s.values = append(s.values, value{bytes: []byte(form), match: Match{Source: k.Source, Name: k.Name}})
			}
		}
	}
	return s
}

func forms(v string) []string {
	out := []string{v}
	for _, escapeHTML := range []bool{true, false} {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(escapeHTML)
		if enc.Encode(v) == nil {
			quoted := strings.TrimSuffix(b.String(), "\n")
			out = append(out, quoted[1:len(quoted)-1])
		}
	}
	if strings.Contains(v, "\n") {
		out = append(out, strings.ReplaceAll(v, "\n", "\r\n"))
	}
	return out
}

// Redact replaces every secret of a whole text and returns what was found,
// each secret once.
func (s *Set) Redact(text string) (string, []Match) {
	f := s.Filter()
	out, found := f.Write([]byte(text))
	rest, more := f.Flush()
	return string(out) + string(rest), Unique(append(found, more...))
}

// Unique drops the repeats of a list of matches.
func Unique(matches []Match) []Match {
	var out []Match
	for _, m := range matches {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}
