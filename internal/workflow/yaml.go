// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"go.yaml.in/yaml/v3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// ExportYAML writes a workflow in the shape of WorkflowWrite, with the keys in
// reading order and a prompt as a block of text.
func ExportYAML(name string, steps []gen.Step) ([]byte, error) {
	raw, err := json.Marshal(gen.WorkflowWrite{Name: name, Steps: steps})
	if err != nil {
		return nil, err
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(node(value, "")); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// keyOrder is the order of the keys of an exported mapping. Other keys follow
// in alphabetical order.
var keyOrder = []string{
	"key", "name", "steps", "type", "agent", "human", "check", "agent_profile", "kind", "action",
	"instruction", "prompt", "timeout_seconds", "skip_without_questions", "skip_for_user_tasks",
	"max_visits", "outcomes", "to",
}

func node(v any, key string) *yaml.Node {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sortKeys(keys)
		n := &yaml.Node{Kind: yaml.MappingNode}
		for _, k := range keys {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, node(t[k], k))
		}
		return n
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode}
		for _, item := range t {
			n.Content = append(n.Content, node(item, key))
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

// ParseYAML reads the YAML of an import into a WorkflowWrite. The schema of
// the contract decides what is valid. The answer names fields and codes and
// never quotes the text of the parser.
func ParseYAML(data []byte, schema *openapi3.SchemaRef) (gen.WorkflowWrite, error) {
	var value any
	if err := yaml.Unmarshal(data, &value); err != nil {
		return gen.WorkflowWrite{}, problem.Invalid(problem.Field("body", gen.InvalidFormat)).WithCause(err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return gen.WorkflowWrite{}, problem.Invalid(problem.Field("body", gen.InvalidFormat)).WithCause(err)
	}
	// Numbers read as float64, like in a request body.
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return gen.WorkflowWrite{}, problem.Invalid(problem.Field("body", gen.InvalidFormat)).WithCause(err)
	}
	if err := schema.Value.VisitJSON(generic, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails()); err != nil {
		fields := problem.Dedupe(problem.SchemaFields(err))
		if len(fields) == 0 {
			fields = []gen.FieldError{problem.Field("body", gen.InvalidFormat)}
		}
		return gen.WorkflowWrite{}, problem.Invalid(fields...).WithCause(errors.New("import does not match the schema"))
	}
	var out gen.WorkflowWrite
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return gen.WorkflowWrite{}, problem.Invalid(problem.Field("body", gen.InvalidFormat)).WithCause(err)
	}
	return out, nil
}
