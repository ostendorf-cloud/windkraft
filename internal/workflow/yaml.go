// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"go.yaml.in/yaml/v4"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// ExportYAML writes a workflow in the shape of WorkflowWrite, with the keys in
// reading order and an instruction as a block of text.
func ExportYAML(name, rules string, steps []gen.Step) ([]byte, error) {
	return encodeYAML(gen.WorkflowWrite{Name: name, Rules: &rules, Steps: steps})
}

// encodeYAML writes a value of the API as YAML. A long line stays one line:
// with wrapping, a comparison would show unchanged text as changed.
func encodeYAML(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	return yaml.Dump(node(value), yaml.WithV3Defaults(), yaml.WithIndent(2), yaml.WithLineWidth(-1))
}

// keyOrder is the order of the keys of an exported mapping. Other keys follow
// in alphabetical order.
var keyOrder = []string{
	"key", "name", "rules", "steps", "type", "agent", "human", "check", "run", "fallbacks", "provider", "account", "model", "independent", "runner_publication", "kind", "action",
	"command_output_chars", "run_warning_tokens", "run_stop_tokens", "task_limit_tokens", "result_schema", "instruction", "timeout_seconds", "read_other_repositories", "skip_without_questions", "person_only", "skip_for_user_tasks",
	"max_visits", "outcomes", "to",
}

func node(v any) *yaml.Node {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sortKeys(keys)
		n := &yaml.Node{Kind: yaml.MappingNode}
		for _, k := range keys {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, node(t[k]))
		}
		return n
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode}
		for _, item := range t {
			n.Content = append(n.Content, node(item))
		}
		return n
	case string:
		n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: t}
		if strings.Contains(t, "\n") {
			n.Style = yaml.LiteralStyle
		}
		return n
	case json.Number:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: t.String()}
	case bool:
		v := "false"
		if t {
			v = "true"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: v}
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}
	}
}

func sortKeys(keys []string) {
	rank := func(k string) int {
		if i := slices.Index(keyOrder, k); i >= 0 {
			return i
		}
		return len(keyOrder)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
}

var unknownField = regexp.MustCompile(`unknown field "([^"]+)"`)

// ParseYAML reads the YAML of an import into a WorkflowWrite. The schema of
// the contract decides what is valid. One document only, no anchors and no
// aliases. The answer names fields and codes and never quotes the text of the
// parser.
func ParseYAML(data []byte, schema *openapi3.SchemaRef) (gen.WorkflowWrite, error) {
	invalid := func(field string, cause error) error {
		return problem.Invalid(problem.Field(field, gen.InvalidFormat)).WithCause(cause)
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return gen.WorkflowWrite{}, invalid("body", err)
	}
	var second yaml.Node
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		return gen.WorkflowWrite{}, invalid("body", errors.New("the import holds more than one document"))
	}
	if hasAlias(&root) {
		return gen.WorkflowWrite{}, invalid("body", errors.New("the import uses an anchor or an alias"))
	}
	var value any
	if err := root.Decode(&value); err != nil {
		return gen.WorkflowWrite{}, invalid("body", err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return gen.WorkflowWrite{}, invalid("body", err)
	}
	// Numbers read as float64, like in a request body.
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return gen.WorkflowWrite{}, invalid("body", err)
	}
	// An export of a release up to 0.8 names skills. The answer names that
	// field, not the instruction the step lacks because of it.
	if field := skillsField(generic); field != "" {
		return gen.WorkflowWrite{}, invalid(field, errors.New("a step names skills"))
	}
	if err := schema.Value.VisitJSON(generic, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails()); err != nil {
		fields := problem.Dedupe(problem.SchemaFields(err))
		if len(fields) == 0 {
			fields = []gen.FieldError{problem.Field("body", gen.InvalidFormat)}
		}
		return gen.WorkflowWrite{}, problem.Invalid(fields...).WithCause(errors.New("import does not match the schema"))
	}
	// The body of an import is text to the validation of the request.
	if fields := problem.NULFields(generic); len(fields) > 0 {
		return gen.WorkflowWrite{}, problem.Invalid(fields...).WithCause(errors.New("import holds a NUL character"))
	}
	var out gen.WorkflowWrite
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&out); err != nil {
		field := "body"
		if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
			field = m[1]
		}
		return gen.WorkflowWrite{}, invalid(field, err)
	}
	return out, nil
}

// skillsField returns the path of the first agent step that names skills.
func skillsField(doc any) string {
	object, _ := doc.(map[string]any)
	steps, _ := object["steps"].([]any)
	for i, s := range steps {
		step, _ := s.(map[string]any)
		agent, _ := step["agent"].(map[string]any)
		if _, ok := agent["skills"]; ok {
			return fmt.Sprintf("steps[%d].agent.skills", i)
		}
	}
	return ""
}

func hasAlias(n *yaml.Node) bool {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return true
	}
	for _, c := range n.Content {
		if hasAlias(c) {
			return true
		}
	}
	return false
}
