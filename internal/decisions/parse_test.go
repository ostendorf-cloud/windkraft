// SPDX-License-Identifier: Elastic-2.0

package decisions_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/decisions"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func record(front, body string) string { return "---\n" + front + "\n---\n\n" + body }

func TestReadRecord(t *testing.T) {
	t.Parallel()
	const path = "decisions/0007-move-sessions.md"
	body := "# Move sessions\n\n## Context\n\nSessions must\nsurvive a restart.\n\nA second paragraph.\n"
	full := decisions.Record{
		Path: path, Number: 7, Title: "Move sessions", Status: "accepted", Date: "2026-03-02",
		Summary: "Sessions must survive a restart.", Body: body,
	}
	with := func(change func(*decisions.Record)) *decisions.Record {
		r := full
		change(&r)
		return &r
	}
	tests := []struct {
		name, content string
		want          *decisions.Record
		reason        string
	}{
		{name: "accepted", content: record("status: accepted\ndate: 2026-03-02", body), want: &full},
		{
			name: "proposed", content: record("status: proposed\ndate: 2026-03-02", body),
			want: with(func(r *decisions.Record) { r.Status = "proposed" }),
		},
		{
			name: "superseded by a number stays as written", content: record("status: superseded\nsuperseded_by: 0010\ndate: 2026-03-02", body),
			want: with(func(r *decisions.Record) { r.Status, r.SupersededBy = "superseded", "0010" }),
		},
		{
			name: "superseded by a name", content: record("status: superseded\nsuperseded_by: 0007-slug\ndate: 2026-03-02", body),
			want: with(func(r *decisions.Record) { r.Status, r.SupersededBy = "superseded", "0007-slug" }),
		},
		{
			name: "retired", content: record("status: retired\nretired_to: skill scripts\ndate: 2026-03-02", body),
			want: with(func(r *decisions.Record) { r.Status, r.RetiredTo = "retired", "skill scripts" }),
		},
		{
			name: "an escaped NUL byte is removed", content: record(`status: "accepted\0"`+"\n"+`superseded_by: "00\x0010"`+"\n"+`retired_to: "\0"`+"\ndate: 2026-03-02", body),
			want: with(func(r *decisions.Record) { r.SupersededBy = "0010" }),
		},
		{
			name: "wrong date", content: record("status: accepted\ndate: 2.3.2026", body),
			want: with(func(r *decisions.Record) { r.Date = "" }),
		},
		{
			name: "no heading and no context", content: record("status: accepted\ndate: 2026-03-02", "```\n# not a title\n```\n"),
			want: with(func(r *decisions.Record) {
				r.Title, r.Summary, r.Body = "move-sessions", "", "```\n# not a title\n```\n"
			}),
		},
		{name: "windows line ends", content: strings.ReplaceAll(record("status: accepted\ndate: 2026-03-02", body), "\n", "\r\n"), want: &full},
		{name: "no front matter", content: body, reason: wire.SkipNoFrontMatter},
		{name: "a status as text", content: "Status: accepted\n\n" + body, reason: wire.SkipNoFrontMatter},
		{name: "front matter without an end", content: "---\nstatus: accepted\n" + body, reason: wire.SkipNoFrontMatter},
		{name: "unknown status", content: record("status: rejected", body), reason: wire.SkipUnknownStatus},
		{name: "no status", content: record("date: 2026-03-02", body), reason: wire.SkipUnknownStatus},
		{name: "too large", content: record("status: accepted", strings.Repeat("a", wire.MaxIndexFile)), reason: wire.SkipTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := decisions.Read([]wire.IndexFile{{Path: path, Content: tt.content}}, nil)
			want := decisions.Content{Records: []decisions.Record{}, Skipped: []wire.SkippedFile{}}
			if tt.want != nil {
				want.Records = append(want.Records, *tt.want)
			} else {
				want.Skipped = append(want.Skipped, wire.SkippedFile{Path: path, Reason: tt.reason})
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("content (-want +got):\n%s", diff)
			}
		})
	}
}

func TestReadKeepsTheConceptAndDropsOtherPaths(t *testing.T) {
	t.Parallel()
	got := decisions.Read([]wire.IndexFile{
		{Path: "CONCEPT.md", Content: "# Shop\x00\n"},
		{Path: "README.md", Content: record("status: accepted", "# No")},
		{Path: "decisions/sub/0001-x.md", Content: record("status: accepted", "# No")},
		{Path: "decisions/0001-x.md", Content: record("status: accepted", "# "+strings.Repeat("t", 300))},
		{Path: "decisions/0001-x.md", Content: record("status: accepted", "# Twice")},
	}, []wire.SkippedFile{{Path: "decisions/0002-y.md", Reason: wire.SkipOverLimit}, {Path: "decisions/0003-z.md", Reason: "made up"}})
	if got.Concept == nil || *got.Concept != "# Shop\n" {
		t.Errorf("concept = %v", got.Concept)
	}
	if len(got.Records) != 1 || len(got.Records[0].Title) != 200 {
		t.Errorf("records = %+v", got.Records)
	}
	if diff := cmp.Diff([]wire.SkippedFile{{Path: "decisions/0002-y.md", Reason: wire.SkipOverLimit}}, got.Skipped); diff != "" {
		t.Errorf("skipped (-want +got):\n%s", diff)
	}
}
