// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestIndexReportStaysBelowTheFrameLimit(t *testing.T) {
	t.Parallel()
	u := &run{id: uuid.New()}
	u.useSecrets(secrets.NewSet([]secrets.Known{{Value: "hunter2-very-secret", Source: secrets.Variable}}))
	index := &workspace.Index{Commit: strings.Repeat("a", 40), Files: []wire.IndexFile{
		{Path: "CONCEPT.md", Content: "the password is hunter2-very-secret"},
	}}
	// From the highest number down, as the workspace returns them. Every line
	// end takes two bytes in the frame.
	for i := 60; i > 0; i-- {
		index.Files = append(index.Files, wire.IndexFile{
			Path: fmt.Sprintf("decisions/%04d-x.md", i), Content: strings.Repeat("\n", 32<<10),
		})
	}
	report, err := indexReport(u, "https://github.com/example/shop", index)
	if err != nil {
		t.Fatal(err)
	}
	data, err := wire.Marshal(report)
	if err != nil {
		t.Fatalf("the frame does not encode: %v", err)
	}
	if len(data) > wire.MaxTextFrame || len(data) < wire.MaxTextFrame-70<<10 {
		t.Errorf("frame of %d bytes", len(data))
	}
	if len(report.Files)+len(report.Skipped) != 61 || len(report.Skipped) == 0 {
		t.Fatalf("%d files, %d skipped", len(report.Files), len(report.Skipped))
	}
	if report.Files[0].Path != "CONCEPT.md" || strings.Contains(report.Files[0].Content, "hunter2") {
		t.Errorf("first file = %+v", report.Files[0])
	}
	if report.Files[1].Path != "decisions/0060-x.md" || report.Skipped[len(report.Skipped)-1] != (wire.SkippedFile{Path: "decisions/0001-x.md", Reason: wire.SkipOverLimit}) {
		t.Errorf("the newest records stay: %s, %+v", report.Files[1].Path, report.Skipped[len(report.Skipped)-1])
	}
}
