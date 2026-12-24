// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// opinionAnswer is the checked result of one run of a round. Which fields are
// set depends on the kind of the run.
type opinionAnswer struct {
	Outcome        string               `json:"outcome"`
	Comment        string               `json:"comment"`
	Agreed         []opinionAgreedPoint `json:"agreed,omitempty"`
	Disputed       []opinionDisputed    `json:"disputed,omitempty"`
	Reactions      []opinionReaction    `json:"reactions,omitempty"`
	Recommendation string               `json:"recommendation,omitempty"`
	Decision       string               `json:"decision,omitempty"`
}

type opinionAgreedPoint struct {
	Statement string `json:"statement"`
	Opinions  []int  `json:"opinions"`
}

type opinionDisputed struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
	Positions []struct {
		Number   int    `json:"number"`
		Position string `json:"position"`
	} `json:"positions"`
}

type opinionReaction struct {
	ID       string                  `json:"id"`
	Reaction gen.OpinionReactionKind `json:"reaction"`
	Reason   string                  `json:"reason"`
}

// opinionOutcomes is the outcome of a run of a kind besides blocked, the schema
// of its result and the fields that outcome needs.
var opinionOutcomes = map[string]struct {
	outcome, schema string
	required        []string
}{
	brief.OpinionKindOpinion:        {"opinion", "OpinionResult", nil},
	brief.OpinionKindSummary:        {"summary", "OpinionSummaryResult", []string{"agreed", "disputed", "recommendation", "decision"}},
	brief.OpinionKindReaction:       {"reactions", "OpinionReactionResult", []string{"reactions"}},
	brief.OpinionKindRecommendation: {"recommendation", "OpinionRecommendationResult", []string{"recommendation", "decision"}},
}

const outcomeBlocked = "blocked"

var (
	opinionSpecOnce sync.Once
	opinionSpec     *openapi3.T
	opinionSpecErr  error
)

func opinionSchema(name string) (*openapi3.SchemaRef, error) {
	opinionSpecOnce.Do(func() {
		opinionSpec, opinionSpecErr = gen.GetSpec()
	})
	if opinionSpecErr != nil {
		return nil, fmt.Errorf("load the contract: %w", opinionSpecErr)
	}
	s := opinionSpec.Components.Schemas[name]
	if s == nil {
		return nil, errors.New("the contract has no schema " + name)
	}
	return s, nil
}

// parseOpinionResult reads the result file of a run of a round and checks it
// against the schema of its kind. An error of type *errInvalidResult says what
// is wrong without quoting the content.
func parseOpinionResult(kind, raw string) (opinionAnswer, error) {
	var none opinionAnswer
	rule, ok := opinionOutcomes[kind]
	if !ok {
		return none, fmt.Errorf("unknown kind of an opinion run: %s", kind)
	}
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
	outcome, _ := obj["outcome"].(string)
	if outcome == outcomeBlocked {
		comment, _ := obj["comment"].(string)
		if utf8.RuneCountInString(comment) > 20000 {
			return none, &errInvalidResult{"The result does not match the contract: comment (too_long)."}
		}
		if SaysNothing(comment) {
			return none, errPlaceholder()
		}
		return opinionAnswer{Outcome: outcomeBlocked, Comment: comment}, nil
	}
	if outcome != rule.outcome {
		return none, &errInvalidResult{fmt.Sprintf("The outcome of this run is %s or blocked.", rule.outcome)}
	}
	for _, f := range rule.required {
		if _, ok := obj[f]; !ok {
			return none, &errInvalidResult{"The outcome " + outcome + " needs the field " + f + "."}
		}
	}
	schema, err := opinionSchema(rule.schema)
	if err != nil {
		return none, err
	}
	if err := schema.Value.VisitJSON(generic, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails()); err != nil {
		var names []string
		for _, f := range problem.Dedupe(problem.SchemaFields(err)) {
			names = append(names, f.Field+" ("+string(f.Code)+")")
		}
		if len(names) == 0 {
			return none, &errInvalidResult{"The result does not match the contract."}
		}
		return none, &errInvalidResult{"The result does not match the contract: " + strings.Join(names, ", ") + "."}
	}
	var out opinionAnswer
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return none, &errInvalidResult{"The result file cannot be read."}
	}
	// The opinion is the comment: it has to say something.
	if kind == brief.OpinionKindOpinion && SaysNothing(out.Comment) {
		return none, &errInvalidResult{"The comment holds no opinion."}
	}
	if SaysNothing(out.Comment) {
		return none, errPlaceholder()
	}
	return out, nil
}

func errPlaceholder() error {
	return &errInvalidResult{PlaceholderDetail}
}

// checkSummary checks what the schema cannot: an agreed point names every
// opinion, a disputed point has one position for every opinion and the IDs of
// the points are unique. numbers are the numbers of the opinions.
func checkSummary(a opinionAnswer, numbers []int) error {
	for i, p := range a.Agreed {
		if !sameNumbers(p.Opinions, numbers) {
			return &errInvalidResult{fmt.Sprintf("agreed[%d] does not name every opinion exactly once.", i)}
		}
	}
	seen := map[string]bool{}
	for i, p := range a.Disputed {
		if seen[p.ID] {
			return &errInvalidResult{"Two disputed points of the result have the same id."}
		}
		seen[p.ID] = true
		got := make([]int, 0, len(p.Positions))
		for _, pos := range p.Positions {
			got = append(got, pos.Number)
		}
		if !sameNumbers(got, numbers) {
			return &errInvalidResult{fmt.Sprintf("disputed[%d] does not have exactly one position for every opinion.", i)}
		}
	}
	return nil
}

func sameNumbers(got, want []int) bool {
	g, w := slices.Clone(got), slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	return slices.Equal(g, w)
}

// checkReactions checks that a reaction answers every point exactly once.
func checkReactions(a opinionAnswer, points []gen.OpinionDisputedPoint) error {
	left := map[string]bool{}
	for _, p := range points {
		left[p.Id] = true
	}
	for _, r := range a.Reactions {
		if !left[r.ID] {
			return &errInvalidResult{"The reactions name a point twice or one that does not exist."}
		}
		delete(left, r.ID)
	}
	if len(left) > 0 {
		return &errInvalidResult{"The reactions do not answer every disputed point."}
	}
	return nil
}

// ShownPoints splits the stored points of a round into what a reader sees: a
// disputed point that every model with a position reacted to with agree counts
// as agreed. It is computed here, no model writes it.
func ShownPoints(agreed []string, disputed []gen.OpinionDisputedPoint) ([]string, []gen.OpinionDisputedPoint) {
	shownAgreed := append([]string{}, agreed...)
	shownDisputed := []gen.OpinionDisputedPoint{}
	for _, p := range disputed {
		all := len(p.Positions) > 0
		for _, pos := range p.Positions {
			all = all && pos.Reaction != nil && *pos.Reaction == gen.Agree
		}
		if all {
			shownAgreed = append(shownAgreed, p.Statement)
		} else {
			shownDisputed = append(shownDisputed, p)
		}
	}
	return shownAgreed, shownDisputed
}
