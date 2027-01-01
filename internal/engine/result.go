// SPDX-License-Identifier: Elastic-2.0

package engine

import (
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
	"github.com/ostendorf-cloud/windkraft/internal/question"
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

// PlaceholderDetail refuses a result whose comment SaysNothing.
const PlaceholderDetail = "The comment of the result is empty or only a placeholder. Write what you did, what you found and why you chose the outcome."

// SaysNothing reports whether a comment is empty, only whitespace or only a
// filler word. It does not judge whether any other comment is good enough.
func SaysNothing(comment string) bool {
	text := strings.TrimSpace(comment)
	if text == "" {
		return true
	}
	text = strings.TrimSpace(strings.TrimRight(text, ".!…"))
	for _, filler := range []string{"placeholder", "todo", "tbd"} {
		if strings.EqualFold(text, filler) {
			return true
		}
	}
	return false
}

type resultRules[T any] struct {
	schema    func() (*openapi3.SchemaRef, error)
	beforeNUL func(any) (any, bool)
	normalize func(any) bool
	// A blocked opinion has no schema and only carries its comment.
	precheck    func(any) (*T, error)
	strict      bool
	comment     func(T) string
	placeholder func(T) error
	invalid     func(string) error
}

func invalidFile(detail string) error { return &errInvalidResult{detail} }

func readResult[T any](raw string, rules resultRules[T]) (T, error) {
	var zero, out T
	if len(raw) > MaxResultBytes {
		return zero, rules.invalid("The result file is larger than 1 MiB.")
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return zero, rules.invalid("The result file is not valid JSON.")
	}
	changed := false
	if rules.beforeNUL != nil {
		value, changed = rules.beforeNUL(value)
	}
	if hasNUL(value) {
		return zero, rules.invalid("The result holds a NUL character, which no text may hold.")
	}
	if rules.normalize != nil && rules.normalize(value) {
		changed = true
	}
	if changed {
		b, err := json.Marshal(value)
		if err != nil {
			return zero, rules.invalid("The result file cannot be read.")
		}
		raw = string(b)
	}
	var checked *T
	if rules.precheck != nil {
		var err error
		checked, err = rules.precheck(value)
		if err != nil {
			return zero, err
		}
	}
	if checked != nil {
		out = *checked
	} else {
		schema, err := rules.schema()
		if err != nil {
			return zero, err
		}
		if detail := SchemaMismatch(schema, value, "The result"); detail != "" {
			return zero, rules.invalid(detail)
		}
		// Tasks and opinions tolerate notes added by the agent.
		d := json.NewDecoder(strings.NewReader(raw))
		if rules.strict {
			d.DisallowUnknownFields()
		}
		if err := d.Decode(&out); err != nil {
			if rules.strict {
				return out, rules.invalid("The result file holds a field the contract does not have.")
			}
			return zero, rules.invalid("The result file cannot be read.")
		}
	}
	if SaysNothing(rules.comment(out)) {
		if rules.placeholder != nil {
			return zero, rules.placeholder(out)
		}
		if rules.strict {
			return out, rules.invalid(PlaceholderDetail)
		}
		return zero, rules.invalid(PlaceholderDetail)
	}
	return out, nil
}

// SchemaMismatch reports field names and codes without quoting submitted values.
func SchemaMismatch(schema *openapi3.SchemaRef, value any, what string) string {
	err := schema.Value.VisitJSON(value, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails())
	if err == nil {
		return ""
	}
	var names []string
	for _, f := range problem.Dedupe(problem.SchemaFields(err)) {
		names = append(names, f.Field+" ("+string(f.Code)+")")
	}
	if len(names) == 0 {
		return what + " does not match the contract."
	}
	return what + " does not match the contract: " + strings.Join(names, ", ") + "."
}

// ParseTurnResult leaves stage and action checks to the orchestrator gate.
func ParseTurnResult(raw string, schema func() (*openapi3.SchemaRef, error)) (gen.OrchestratorTurnResult, error) {
	return readResult(raw, resultRules[gen.OrchestratorTurnResult]{
		schema: schema, strict: true, invalid: func(detail string) error { return &InvalidResult{Detail: detail} },
		comment: func(out gen.OrchestratorTurnResult) string { return out.Comment },
	})
}

func taskFields(value any) (any, bool) {
	if m, ok := value.(map[string]any); ok && m["outcome"] == workflow.BlockedOutcome {
		// A blocked result carries its comment only. Even NUL in other fields is ignored.
		reduced := map[string]any{"outcome": m["outcome"]}
		if c, ok := m["comment"]; ok {
			reduced["comment"] = c
		}
		return reduced, true
	}
	// Dropped before every check: an unknown value counts as a missing one.
	return value, dropUnknownReturnReason(value)
}

// ParseResult reads the content of a result file. It checks the size, the
// schema of the contract and that the comment says something. An error of type
// *errInvalidResult says what is wrong without quoting the content.
func ParseResult(raw string) (gen.AgentResult, error) {
	out, err := readResult(raw, resultRules[gen.AgentResult]{
		schema: agentResultSchema, beforeNUL: taskFields, normalize: normalizeOptions,
		comment: func(out gen.AgentResult) string { return out.Comment }, invalid: invalidFile,
	})
	if err != nil {
		return gen.AgentResult{}, err
	}

	if out.Questions != nil {
		seen := map[string]bool{}
		for _, q := range *out.Questions {
			if seen[q.Id] {
				return gen.AgentResult{}, &errInvalidResult{"Two questions of the result have the same id."}
			}
			seen[q.Id] = true
			if msg := question.CheckOptions(q); msg != "" {
				return gen.AgentResult{}, &errInvalidResult{msg}
			}
		}
	}
	return out, nil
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

// dropUnknownReturnReason removes a return_reason that is not one of the
// contract, so the schema does not refuse the result for it. checkReturnReason
// refuses the result afterwards when the outcome needs the field. It reports
// whether it changed anything.
func dropUnknownReturnReason(v any) bool {
	root, ok := v.(map[string]any)
	if !ok {
		return false
	}
	reason, ok := root["return_reason"]
	if !ok {
		return false
	}
	if text, ok := reason.(string); ok && gen.AgentResultReturnReason(text).Valid() {
		return false
	}
	delete(root, "return_reason")
	return true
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
