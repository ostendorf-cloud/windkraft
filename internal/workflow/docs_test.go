// SPDX-License-Identifier: Elastic-2.0

package workflow_test

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func TestGettingStartedConditionalAnswers(t *testing.T) {
	testutil.ClearEnvironment()
	builtins, err := workflow.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	var direct, skip bool
	for _, w := range builtins {
		if w.Key != workflow.BuiltinDefault {
			continue
		}
		for _, step := range w.Steps {
			switch step.Key {
			case "research":
				for _, outcome := range step.Outcomes {
					if outcome.Key == "no_questions" && outcome.To == "plan" {
						direct = true
					}
				}
			case "answers":
				skip = workflow.SkipsWithoutQuestions(step)
			}
		}
	}
	if !direct || !skip {
		t.Fatal("Default changed its paths to Plan. Review the getting started guides.")
	}
	docs := os.DirFS("../../docs")
	for locale, pattern := range map[string]string{
		"":   `(?i)\bAnswers\b[^.\n]*\bonly (if|when|for)\b[^.\n]*\bquestions\b`,
		"de": `(?i)\bAnswers\b[^.\n]*\bnur\b[^.\n]*\bFragen\b`,
	} {
		conditional := regexp.MustCompile(pattern)
		for _, page := range []string{"2.quick-start.md", "3.first-run.md"} {
			file := path.Join(locale, "01.getting-started", page)
			content, err := fs.ReadFile(docs, file)
			if err != nil {
				t.Fatal(err)
			}
			if !conditional.Match(content) {
				t.Errorf("%s must explain when Answers waits for questions", file)
			}
		}
	}
}
