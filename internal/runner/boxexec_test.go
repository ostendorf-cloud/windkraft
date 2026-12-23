// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

// mise install and the plugin list run what a repository says: no token of the
// runner reaches them.
func TestProgramsThatRunTheRepositoryGetNoTokenOfTheRunner(t *testing.T) {
	t.Parallel()
	b := &runBox{sandbox: boundary.None{}}
	run := b.exec([]string{"PATH=/usr/bin:/bin", "MISE_GITHUB_TOKEN=gh-secret", "MISE_SOPS_AGE_KEY=age-secret", "MISE_JOBS=2", "NPM_TOKEN=npm-secret"}, t.TempDir(), time.Minute)
	out, err := run(t.Context(), "env")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Stdout, "secret") || !strings.Contains(out.Stdout, "MISE_JOBS=2") {
		t.Errorf("environment = %s", out.Stdout)
	}
}
