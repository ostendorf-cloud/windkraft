// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const importPath = "/orchestrator/rules/import"

func ruleTexts(rules []gen.OrchestratorRule) []string {
	out := make([]string, 0, len(rules))
	for _, r := range rules {
		out = append(out, r.Text)
	}
	return out
}

func (e *conversationEnv) rules() []gen.OrchestratorRule {
	e.t.Helper()
	return decode[gen.OrchestratorRuleList](e.t, e.do(http.MethodGet, "/orchestrator/rules", nil), http.StatusOK).Items
}

func importOf(rules ...map[string]any) map[string]any { return map[string]any{"rules": rules} }

func numberedRules(n int, text string) []map[string]any {
	out := make([]map[string]any, 0, n)
	for i := range n {
		out = append(out, map[string]any{"text": fmt.Sprintf("%03d %s", i, text)})
	}
	return out
}

func fieldsOf(p gen.Problem) []string {
	var out []string
	if p.Errors != nil {
		for _, f := range *p.Errors {
			out = append(out, f.Field+":"+string(f.Code))
		}
	}
	slices.Sort(out)
	return out
}

func TestAnImportAddsItsRulesInOrder(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	decode[gen.OrchestratorRule](t, e.do(http.MethodPost, "/orchestrator/rules", map[string]any{"text": "Already there."}), http.StatusCreated)
	rules := numberedRules(40, "Ask first.")
	for i := 30; i < 40; i++ {
		rules[i]["project_id"] = e.project.Id
	}
	added := decode[gen.OrchestratorRuleList](t, e.do(http.MethodPost, importPath, importOf(rules...)), http.StatusCreated).Items
	want := make([]string, 0, len(rules))
	for _, r := range rules {
		want = append(want, r["text"].(string))
	}
	if got := ruleTexts(added); !slices.Equal(got, want) {
		t.Errorf("added = %v", got)
	}
	if got := ruleTexts(e.rules()); !slices.Equal(got, append([]string{"Already there."}, want...)) {
		t.Errorf("list = %v", got)
	}
	if first, last := added[0], added[39]; first.ProjectId != nil || !first.Enabled || last.ProjectId == nil || *last.ProjectId != e.project.Id {
		t.Errorf("first = %+v, last = %+v", first, last)
	}
}

func TestARefusedImportAddsNothing(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	good := map[string]any{"text": "A good rule."}
	unknown := map[string]any{"text": "Of no project.", "project_id": uuid.New()}
	for name, tc := range map[string]struct {
		body   map[string]any
		status int
		code   gen.ErrorCode
		fields []string
	}{
		"a rule that is too long": {
			importOf(good, map[string]any{"text": strings.Repeat("x", 501)}),
			http.StatusBadRequest, gen.ValidationFailed,
			[]string{"rules[1].text:too_long"},
		},
		"blank texts and unknown projects, all at once": {
			importOf(good, unknown, map[string]any{"text": "   "}),
			http.StatusBadRequest, gen.ValidationFailed,
			[]string{"rules[1].project_id:unknown_project", "rules[2].text:required"},
		},
		"more than 100 rules": {importOf(numberedRules(101, "r")...), http.StatusBadRequest, gen.ValidationFailed, []string{"rules:too_long"}},
		"more than 16,000 bytes": {
			importOf(numberedRules(16, strings.Repeat("ä", 496))...), http.StatusConflict, gen.Conflict, nil,
		},
		"no rule": {importOf([]map[string]any{}...), http.StatusBadRequest, gen.ValidationFailed, []string{"rules:too_short"}},
	} {
		p := expectProblem(t, e.do(http.MethodPost, importPath, tc.body), tc.status, tc.code)
		if got := fieldsOf(p); !slices.Equal(got, tc.fields) {
			t.Errorf("%s: fields = %v, want %v", name, got, tc.fields)
		}
		if n := len(e.rules()); n != 0 {
			t.Fatalf("%s: %d rules were added", name, n)
		}
	}
}

func TestAnImportStaysInsideTheNumberOfRules(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	off := numberedRules(99, strings.Repeat("ä", 400))
	for _, r := range off {
		r["enabled"] = false
	}
	// Rules that are off take no room in the brief and count for the 100.
	decode[gen.OrchestratorRuleList](t, e.do(http.MethodPost, importPath, importOf(off...)), http.StatusCreated)
	p := expectProblem(t, e.do(http.MethodPost, importPath, importOf(numberedRules(2, "r")...)), http.StatusConflict, gen.Conflict)
	if !strings.Contains(*p.Detail, "more than 100") {
		t.Errorf("detail = %s", *p.Detail)
	}
	decode[gen.OrchestratorRuleList](t, e.do(http.MethodPost, importPath, importOf(numberedRules(1, "r")...)), http.StatusCreated)
	if n := len(e.rules()); n != 100 {
		t.Errorf("%d rules", n)
	}
}

func TestOnlyASessionImportsRules(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	body := importOf(map[string]any{"text": "A rule."})
	expectProblem(t, e.withToken(http.MethodPost, importPath, body), http.StatusForbidden, gen.SessionRequired)
	token := e.orchestratorToken()
	if rec := e.asToken(token, http.MethodPost, importPath, "why", body); rec.Code != http.StatusForbidden {
		t.Errorf("the orchestrator: %d %s", rec.Code, rec.Body.String())
	}
	if n := len(e.rules()); n != 0 {
		t.Errorf("%d rules were added", n)
	}
}

func TestTheSmallModelGetsTheRulesOfAPerson(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	rules := numberedRules(28, strings.Repeat("Regel für alle. ", 7))
	decode[gen.OrchestratorRuleList](t, e.do(http.MethodPost, importPath, importOf(rules...)), http.StatusCreated)
	e.say("Hello")
	start := e.turn()
	for _, want := range []string{"the first of two stages", rules[0]["text"].(string)[:20], "027 Regel für alle."} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, start.Brief)
		}
	}
	e.finish(start, done(nil))
	if turns := e.turns(); len(turns) != 1 || turns[0].Stage != gen.StageSort {
		t.Errorf("turns = %+v", turns)
	}
}
