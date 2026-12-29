// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocumentedContextLimits(t *testing.T) {
	t.Parallel()
	v := view{History: []string{"result"}, Reported: []string{"report"}}
	v.OtherTasks, v.RecentlyMerged = []TaskLine{{}}, []TaskLine{{}}
	v.DefaultBranch = "main"
	v.Decisions = &Decisions{Concept: true}
	v.ReadonlyRepositories = []string{"repo"}
	labels := map[string][2]string{
		"Earlier results":                  {"Earlier results get up to", "Frühere Ergebnisse erhalten bis zu"},
		"Reported again":                   {"repeat reports", "erneute Meldungen"},
		"Other open tasks of this project": {"open tasks", "offene Aufgaben"},
		"Recently merged into main":        {"recently completed tasks", "zuletzt erledigte Aufgaben"},
		"Concept and decision records":     {"decisions and concept", "Entscheidungen und Konzept"},
		"Other repositories (read only)":   {"other repositories", "andere Repositorys"},
	}
	groups := v.contextGroups()
	if len(groups) != len(labels) {
		t.Fatal("missing context group")
	}
	for i, lang := range []string{"", "de"} {
		check := func(file string, wants ...string) {
			t.Helper()
			path := filepath.Join("..", "..", "docs", lang, "03.concepts", file)
			page, err := os.ReadFile(path) //nolint:gosec // Both paths are repository documentation.
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range wants {
				if !strings.Contains(string(page), want) {
					t.Errorf("%s lacks %q", path, want)
				}
			}
		}
		check("1.tasks.md", fmt.Sprintf([]string{"up to %d active tasks", "bis zu %d aktive Aufgaben"}[i], MaxOtherTasks), fmt.Sprintf([]string{"up to %d recently completed tasks", "bis zu %d zuletzt erledigte Aufgaben"}[i], MaxMergedTasks))
		var wants []string
		for _, g := range groups {
			label, ok := labels[g.title]
			if !ok {
				t.Fatal(g.title)
			}
			size := fmt.Sprint(g.limit)
			if g.limit >= 1000 {
				size = fmt.Sprintf("%d%s%03d", g.limit/1000, []string{",", "."}[i], g.limit%1000)
			}
			wants = append(wants, label[i]+" "+size)
		}
		check("3.runners-and-sessions.md", wants...)
	}
}
