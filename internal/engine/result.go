// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// MaxResultBytes is the largest result file the server reads, as the contract
// says for the frame of a finished run.
const MaxResultBytes = 1 << 20

// errInvalidResult is a result the server cannot use. The text is safe to show
// in a comment: it names fields and never quotes the result.
type errInvalidResult struct{ detail string }

func (e *errInvalidResult) Error() string { return e.detail }

var (
	schemaOnce sync.Once
	schemaRef  *openapi3.SchemaRef
	schemaErr  error
)

// agentResultSchema returns the schema AgentResult of the contract.
func agentResultSchema() (*openapi3.SchemaRef, error) {
	schemaOnce.Do(func() {
		spec, err := gen.GetSpec()
		if err != nil {
			schemaErr = fmt.Errorf("load the contract: %w", err)
			return
		}
		schemaRef = spec.Components.Schemas["AgentResult"]
		if schemaRef == nil {
			schemaErr = errors.New("the contract has no schema AgentResult")
		}
	})
	return schemaRef, schemaErr
}

// ParseResult reads the content of a result file. It checks the size and the
// schema of the contract. An error of type *errInvalidResult says what is wrong
// without quoting the content.
func ParseResult(raw string) (gen.AgentResult, error) {
	if len(raw) > MaxResultBytes {
		return gen.AgentResult{}, &errInvalidResult{"The result file is larger than 1 MiB."}
	}
	var generic any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		return gen.AgentResult{}, &errInvalidResult{"The result file is not valid JSON."}
	}
	if m, ok := generic.(map[string]any); ok && m["outcome"] == workflow.BlockedOutcome {
		// A blocked result carries its comment only: every other field is
		// ignored, so it need not be valid.
		reduced := map[string]any{"outcome": m["outcome"]}
		if c, ok := m["comment"]; ok {
			reduced["comment"] = c
		}
		generic = reduced
		b, err := json.Marshal(reduced)
		if err != nil {
			return gen.AgentResult{}, &errInvalidResult{"The result file cannot be read."}
		}
		raw = string(b)
	}
	if hasNUL(generic) {
		return gen.AgentResult{}, &errInvalidResult{"The result holds a NUL character, which no text may hold."}
	}
	if normalizeOptions(generic) {
		b, err := json.Marshal(generic)
		if err != nil {
			return gen.AgentResult{}, &errInvalidResult{"The result file cannot be read."}
		}
		raw = string(b)
	}
	schema, err := agentResultSchema()
	if err != nil {
		return gen.AgentResult{}, err
	}
	if err := schema.Value.VisitJSON(generic, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails()); err != nil {
		fields := problem.Dedupe(problem.SchemaFields(err))
		names := make([]string, 0, len(fields))
		for _, f := range fields {
			names = append(names, f.Field+" ("+string(f.Code)+")")
		}
		if len(names) == 0 {
			return gen.AgentResult{}, &errInvalidResult{"The result does not match the contract."}
		}
		return gen.AgentResult{}, &errInvalidResult{"The result does not match the contract: " + strings.Join(names, ", ") + "."}
	}
	// Unknown fields are ignored: an agent may add notes of its own.
	var out gen.AgentResult
	if err := json.NewDecoder(bytes.NewReader([]byte(raw))).Decode(&out); err != nil {
		return gen.AgentResult{}, &errInvalidResult{"The result file cannot be read."}
	}
	if out.Questions != nil {
		seen := map[string]bool{}
		for _, q := range *out.Questions {
			if seen[q.Id] {
				return gen.AgentResult{}, &errInvalidResult{"Two questions of the result have the same id."}
			}
			seen[q.Id] = true
			if msg := checkQuestionOptions(q); msg != "" {
				return gen.AgentResult{}, &errInvalidResult{msg}
			}
		}
	}
	return out, nil
}

// checkQuestionOptions applies the rules of the kinds of a question and returns
// the message of the first rule it breaks, or an empty text. The message names
// the question by its id, which the schema limits to safe characters.
func checkQuestionOptions(q gen.Question) string {
	kind := gen.Text
	if q.Kind != nil {
		kind = *q.Kind
	}
	var options []gen.QuestionOption
	if q.Options != nil {
		options = *q.Options
	}
	var recommended []string
	if q.RecommendedOptions != nil {
		recommended = *q.RecommendedOptions
	}
	prefix := "Question " + q.Id + " "
	if kind == gen.Text {
		if len(options) > 0 || len(recommended) > 0 {
			return prefix + "is a text question and has options or recommended options."
		}
		return ""
	}
	if len(options) < 2 || len(options) > 10 {
		return prefix + "needs 2 to 10 options."
	}
	trimmed := make(map[string]bool, len(options))
	labels := make(map[string]bool, len(options))
	for _, o := range options {
		label := strings.TrimSpace(o.Label)
		if label == "" {
			return prefix + "has an option with an empty label."
		}
		if trimmed[label] {
			return prefix + "has two options with the same label."
		}
		trimmed[label] = true
		labels[o.Label] = true
	}
	seen := make(map[string]bool, len(recommended))
	for _, r := range recommended {
		if !labels[r] {
			return prefix + "recommends an option that it does not have."
		}
		if seen[r] {
			return prefix + "recommends an option twice."
		}
		seen[r] = true
	}
	if kind == gen.Single && len(recommended) > 1 {
		return prefix + "is a single choice and recommends more than one option."
	}
	return ""
}

// normalizeOptions turns an option of a question that an agent wrote as plain
// text into the object of the contract with that text as its label. Agents write
// options that way often, and the meaning is clear, so the run is not failed for
// it. It reports whether it changed anything.
func normalizeOptions(v any) bool {
	root, ok := v.(map[string]any)
	if !ok {
		return false
	}
	questions, ok := root["questions"].([]any)
	if !ok {
		return false
	}
	changed := false
	for _, q := range questions {
		question, ok := q.(map[string]any)
		if !ok {
			continue
		}
		options, ok := question["options"].([]any)
		if !ok {
			continue
		}
		for i, o := range options {
			if text, ok := o.(string); ok {
				options[i] = map[string]any{"label": text}
				changed = true
			}
		}
	}
	return changed
}

// hasNUL reports whether a decoded JSON value holds a NUL character in a text
// or a name. The database cannot store one.
func hasNUL(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.ContainsRune(x, 0)
	case []any:
		for _, e := range x {
			if hasNUL(e) {
				return true
			}
		}
	case map[string]any:
		for k, e := range x {
			if strings.ContainsRune(k, 0) || hasNUL(e) {
				return true
			}
		}
	}
	return false
}

var (
	ownerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	repoName  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	digits    = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
)

// PullRequest names a pull request on GitHub.
type PullRequest struct {
	Owner, Repo string
	Number      int
}

// ParsePullRequestURL reads a pull request address strictly: https, host
// github.com, no user, port, query or fragment, and the path
// /owner/repo/pull/number.
func ParsePullRequestURL(raw string) (PullRequest, error) {
	bad := errors.New("not a pull request address of GitHub")
	if len(raw) > 300 {
		return PullRequest{}, bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return PullRequest{}, bad
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "pull" || !ownerName.MatchString(parts[0]) || !repoName.MatchString(parts[1]) ||
		!digits.MatchString(parts[3]) || strings.HasPrefix(u.Path, "//") {
		return PullRequest{}, bad
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil {
		return PullRequest{}, bad
	}
	return PullRequest{Owner: parts[0], Repo: parts[1], Number: n}, nil
}

// URL is the canonical address of the pull request.
func (p PullRequest) URL() string {
	return "https://github.com/" + p.Owner + "/" + p.Repo + "/pull/" + strconv.Itoa(p.Number)
}

// RepositoryOf reads the owner and the name of a repository address in the SSH
// or the HTTPS form.
func RepositoryOf(raw string) (owner, repo string, err error) {
	rest := ""
	switch {
	case strings.HasPrefix(raw, "git@github.com:"):
		rest = strings.TrimPrefix(raw, "git@github.com:")
	case strings.HasPrefix(raw, "https://github.com/"):
		rest = strings.TrimPrefix(raw, "https://github.com/")
	default:
		return "", "", errors.New("not a repository address of GitHub")
	}
	rest = strings.TrimSuffix(rest, ".git")
	owner, repo, ok := strings.Cut(rest, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return "", "", errors.New("not a repository address of GitHub")
	}
	return owner, repo, nil
}

// PullRequestBelongs reports whether the pull request is in the repository.
func PullRequestBelongs(pullRequest, repository string) bool {
	pr, err := ParsePullRequestURL(pullRequest)
	if err != nil {
		return false
	}
	owner, repo, err := RepositoryOf(repository)
	if err != nil {
		return false
	}
	return strings.EqualFold(pr.Owner, owner) && strings.EqualFold(pr.Repo, repo)
}
