// SPDX-License-Identifier: Elastic-2.0

// Package decisions keeps the decision records and the concepts a runner
// reports from the repositories, and serves them. Git is the source: a copy is
// read only and can be rebuilt. Every text comes from a repository and is data.
package decisions

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Limits of the values of a record, in characters.
const (
	maxTitle     = 200
	maxSummary   = 500
	maxReference = 200
)

// Record is one decision record.
type Record struct {
	Path   string
	Number int32
	Title  string
	Status string
	// Date is YYYY-MM-DD, empty when the file names none.
	Date string
	// SupersededBy and RetiredTo are the text of the file, empty when it has
	// none.
	SupersededBy, RetiredTo string
	Summary                 string
	// Body is the Markdown after the front matter.
	Body string
}

// Content is what a report holds after it is read.
type Content struct {
	// Concept is the text of CONCEPT.md, nil when the repository has none.
	Concept *string
	Records []Record
	Skipped []wire.SkippedFile
}

// Read reads the files of a report. A path that is neither the concept nor a
// record is dropped, and so is the second file of a path. A file that is not
// read is named with the reason.
func Read(files []wire.IndexFile, skipped []wire.SkippedFile) Content {
	out := Content{Records: []Record{}, Skipped: []wire.SkippedFile{}}
	seen := map[string]bool{}
	skip := func(path, reason string) {
		if len(out.Skipped) < wire.MaxIndexSkipped {
			out.Skipped = append(out.Skipped, wire.SkippedFile{Path: path, Reason: reason})
		}
	}
	reasons := []string{wire.SkipNoFrontMatter, wire.SkipUnknownStatus, wire.SkipTooLarge, wire.SkipOverLimit}
	for _, f := range skipped {
		if wire.IndexPath(f.Path) && slices.Contains(reasons, f.Reason) && !seen[f.Path] {
			seen[f.Path] = true
			skip(f.Path, f.Reason)
		}
	}
	for _, f := range files {
		if !wire.IndexPath(f.Path) || seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		if utf8.RuneCountInString(f.Content) > wire.MaxIndexFile {
			skip(f.Path, wire.SkipTooLarge)
			continue
		}
		text := clean(f.Content)
		if f.Path == wire.ConceptFile {
			out.Concept = &text
			continue
		}
		record, reason := parseRecord(f.Path, text)
		switch {
		case reason != "":
			skip(f.Path, reason)
		case len(out.Records) == wire.MaxDecisionRecords:
			skip(f.Path, wire.SkipOverLimit)
		default:
			out.Records = append(out.Records, record)
		}
	}
	slices.SortFunc(out.Skipped, func(a, b wire.SkippedFile) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// clean makes a text safe to store: valid UTF-8 without a NUL byte.
func clean(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "")
}

// parseRecord reads a record, or returns why it is not read.
func parseRecord(path, text string) (Record, string) {
	front, body, ok := frontMatter(text)
	if !ok {
		return Record{}, wire.SkipNoFrontMatter
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(front), &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return Record{}, wire.SkipNoFrontMatter
	}
	// The values are taken as they are written: a YAML number such as 0010
	// would become 8.
	values := map[string]string{}
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		if v := pairs[i+1]; v.Kind == yaml.ScalarNode && v.Tag != "!!null" {
			// Cleaned again: an escape such as "\0" is a NUL byte only now.
			values[pairs[i].Value] = strings.TrimSpace(clean(v.Value))
		}
	}
	r := Record{Path: path, Status: values["status"], Body: body}
	switch r.Status {
	case "proposed", "accepted", "superseded", "retired":
	default:
		return Record{}, wire.SkipUnknownStatus
	}
	name := strings.TrimSuffix(strings.TrimPrefix(path, wire.DecisionsDir+"/"), ".md")
	number, slug, _ := strings.Cut(name, "-")
	n, _ := strconv.ParseInt(number, 10, 32) // The pattern of the path has four digits.
	r.Number = int32(n)
	if day, err := time.Parse(time.DateOnly, values["date"]); err == nil && day.Year() > 0 {
		r.Date = values["date"]
	}
	r.SupersededBy = cut(oneLine(values["superseded_by"]), maxReference)
	r.RetiredTo = cut(oneLine(values["retired_to"]), maxReference)
	title, summary := headings(body)
	if title == "" {
		title = slug
	}
	r.Title, r.Summary = cut(title, maxTitle), cut(summary, maxSummary)
	return r, ""
}

// frontMatter splits a text into its front matter and the Markdown after it.
func frontMatter(text string) (front, body string, ok bool) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", "", false
	}
	for at := 0; at < len(rest); {
		line, _, _ := strings.Cut(rest[at:], "\n")
		if strings.TrimRight(line, " \t") == "---" {
			return rest[:at], strings.TrimLeft(rest[min(at+len(line)+1, len(rest)):], "\n"), true
		}
		at += len(line) + 1
	}
	return "", "", false
}

// headings returns the first heading of level 1 and the first paragraph below
// the heading Context. Lines in a fenced code block are no headings.
func headings(body string) (title, summary string) {
	var paragraph []string
	fence, inContext, done := "", false, false
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		isFence := strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
		isHeading := strings.HasPrefix(line, "#")
		if inContext && !done {
			switch {
			case isFence || isHeading || (trimmed == "" && len(paragraph) > 0):
				done = true
			case trimmed != "":
				paragraph = append(paragraph, trimmed)
			}
		}
		if isFence {
			fence = trimmed[:3]
			continue
		}
		if t, ok := strings.CutPrefix(line, "# "); ok && title == "" {
			title = oneLine(t)
		}
		if name, ok := strings.CutPrefix(line, "## "); ok && !done {
			inContext = strings.TrimSpace(name) == "Context"
		}
	}
	return title, oneLine(strings.Join(paragraph, " "))
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
