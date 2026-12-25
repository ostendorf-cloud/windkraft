// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func TestToolsReadValuesAndNamesAsTheCommandDoes(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{}
	cs := connect(t, f)
	for _, tt := range []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"tasks_list", map[string]any{"states": []string{"Active"}}, []string{"state=active"}},
		{
			"task_create",
			map[string]any{"project": "SHOP", "title": "x", "priority": "High", "ask_level": "Owner_Decisions", "workflow": "DEFAULT"},
			[]string{`"priority":"high"`, `"ask_level":"owner_decisions"`, `"workflow_id":"` + workflowID.String() + `"`},
		},
		{"task_update", map[string]any{"ref": taskID.String(), "priority": " LOW "}, []string{`"priority":"low"`}},
		{"task_rebind", map[string]any{"ref": taskID.String(), "runner": "WORKSTATION"}, []string{runnerID.String()}},
	} {
		if res := callTool(t, cs, tt.tool, tt.args); res.IsError {
			t.Errorf("%s: %s", tt.tool, text(res))
			continue
		}
		for _, want := range tt.want {
			if c := f.last(); !strings.Contains(c.query+c.body, want) {
				t.Errorf("%s sent no %s: %+v", tt.tool, want, c)
			}
		}
	}
}

func TestToolsRefuseATextThatIsTooLong(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{}
	cs := connect(t, f)
	comment, description := strings.Repeat("ä", cli.MaxComment+1), strings.Repeat("ä", cli.MaxDescription+1)
	for tool, args := range map[string]map[string]any{
		"task_comment": {"ref": taskID.String(), "body": comment},
		"task_respond": {"ref": taskID.String(), "comment": comment},
		"task_create":  {"project": "shop", "title": "x", "description": description},
		"task_update":  {"ref": taskID.String(), "description": description},
		"send_message": {"text": strings.Repeat("ä", cli.MaxMessage+1)},
	} {
		if res := callTool(t, cs, tool, args); !res.IsError || !strings.Contains(text(res), "has more than") {
			t.Errorf("%s = %.200s", tool, text(res))
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("%d calls were made", len(f.calls))
	}
}
