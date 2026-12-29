// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

const outcomeReport = "report"

// UsageReviewRows are the rows of the input of a review by their id.
func UsageReviewRows(n gen.UsageReviewNumbers) map[string]gen.UsageReviewRow {
	out := map[string]gen.UsageReviewRow{n.Totals.Id: n.Totals}
	lists := [][]gen.UsageReviewRow{n.Accounts, n.Steps, n.Projects, n.Tasks, n.Signals, n.Counts}
	for _, optional := range []*[]gen.UsageReviewRow{n.Plugins, n.Skills} {
		if optional != nil {
			lists = append(lists, *optional)
		}
	}
	for _, rows := range lists {
		for _, r := range rows {
			out[r.Id] = r
		}
	}
	return out
}

// EncodeUsageNumbers writes the input of a review as the run reads it. It keeps
// < and > as they are: the brief escapes its fence itself.
func EncodeUsageNumbers(n gen.UsageReviewNumbers) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// Put costs and notice evidence before the optional lists of detail.
	input := struct {
		Summary *gen.UsageSummary `json:"summary,omitempty"`
		gen.UsageReviewNumbers
	}{n.Summary, n}
	if err := enc.Encode(input); err != nil {
		return nil, fmt.Errorf("write the numbers: %w", err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

type usageAnswer struct {
	Outcome  string                         `json:"outcome"`
	Comment  string                         `json:"comment"`
	Findings []gen.UsageReviewResultFinding `json:"findings"`
}

// parseUsageReviewResult reads the result file of the run of a review and
// checks it against the schema and the input. An error of type
// *errInvalidResult says what is wrong without quoting the content. The
// findings are sorted by the tokens of their main id.
func parseUsageReviewResult(raw string, numbers gen.UsageReviewNumbers) (usageAnswer, error) {
	var none usageAnswer
	if len(raw) > MaxResultBytes {
		return none, &errInvalidResult{"The result file is larger than 1 MiB."}
	}
	var generic any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		return none, &errInvalidResult{"The result file is not valid JSON."}
	}
	if hasNUL(generic) {
		return none, &errInvalidResult{"The result holds a NUL character, which no text may hold."}
	}
	obj, ok := generic.(map[string]any)
	if !ok {
		return none, &errInvalidResult{"The result does not match the contract."}
	}
	switch obj["outcome"] {
	case outcomeBlocked:
	case outcomeReport:
		if _, ok := obj["findings"]; !ok {
			return none, &errInvalidResult{"The outcome report needs the field findings."}
		}
	default:
		return none, &errInvalidResult{"The outcome of this run is report or blocked."}
	}
	schema, err := opinionSchema("UsageReviewResult")
	if err != nil {
		return none, err
	}
	if err := schema.Value.VisitJSON(generic, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails()); err != nil {
		var names []string
		for _, f := range problem.Dedupe(problem.SchemaFields(err)) {
			names = append(names, f.Field+" ("+string(f.Code)+")")
		}
		return none, &errInvalidResult{"The result does not match the contract: " + strings.Join(names, ", ") + "."}
	}
	var out usageAnswer
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return none, &errInvalidResult{"The result does not match the contract."}
	}
	if SaysNothing(out.Comment) {
		return none, errPlaceholder()
	}
	if out.Outcome == outcomeBlocked {
		out.Findings = nil
		return out, nil
	}
	rows := UsageReviewRows(numbers)
	tokens := func(id string) int64 { return num(rows[id].TotalTokens) }
	main := map[string]bool{}
	for i, f := range out.Findings {
		for _, ref := range f.Refs {
			if _, ok := rows[ref]; !ok {
				return none, &errInvalidResult{fmt.Sprintf("Finding %d names an id that is not in the input.", i+1)}
			}
		}
		id := f.Refs[0]
		switch {
		case tokens(id) <= 0:
			return none, &errInvalidResult{fmt.Sprintf("The main id of finding %d has no tokens.", i+1)}
		case main[id]:
			return none, &errInvalidResult{fmt.Sprintf("Finding %d has the main id of another finding.", i+1)}
		}
		main[id] = true
	}
	slices.SortStableFunc(out.Findings, func(a, b gen.UsageReviewResultFinding) int {
		return cmp.Compare(tokens(b.Refs[0]), tokens(a.Refs[0]))
	})
	return out, nil
}
