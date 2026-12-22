// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"net/http"
	"strings"
	"testing"
)

func TestTaskToolsSetDependencies(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)
	other := "0192f0a0-0000-7000-8000-0000000000fe"
	res := callTool(t, cs, "task_update", map[string]any{"ref": taskID.String(), "add_blocked_by": []string{other}})
	if res.IsError {
		t.Fatal(text(res))
	}
	if c := f.last(); c.method != http.MethodPatch || !strings.Contains(c.body, `"blocked_by":[`) {
		t.Errorf("update call = %+v", c)
	}
	if res := callTool(t, cs, "task_update", map[string]any{"ref": taskID.String(), "remove_blocked_by": []string{"999"}}); !res.IsError {
		t.Error("removing a link that is not there is an error")
	}
}
