// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// RunnerEnv gives a test runner its own home even when the caller uses
// a custom Codex directory or authenticates with an API key.
func RunnerEnv(home string) []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "HOME" || name == "CODEX_HOME" || name == "CODEX_API_KEY"
	})
	return append(env, "HOME="+home)
}

// ClearEnvironment unsets every variable that would tie a test to what runs
// around it. A Git hook sets GIT_* variables such as GIT_DIR, with which git
// works on the repository of the hook. A run of windkraft sets WINDKRAFT_*
// variables, such as the path of its result file.
// WINDKRAFT_TEST_DATABASE_URL stays: it is a setting of the tests.
func ClearEnvironment() {
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if ok && name != "WINDKRAFT_TEST_DATABASE_URL" && (strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "WINDKRAFT_")) {
			_ = os.Unsetenv(name)
		}
	}
}

// surroundingMarker tells a test binary that it is the one started as a hook
// would start it. Its name has none of the prefixes ClearEnvironment removes.
const surroundingMarker = "SURROUNDING_REPOSITORY_CHILD"

// CheckSurroundingRepository fails the test when a test of this package, started
// with the variables of a Git hook, writes into the repository of the hook. It
// runs the test binary again, so it covers the TestMain of the package.
func CheckSurroundingRepository(t *testing.T) {
	t.Helper()
	if os.Getenv(surroundingMarker) != "" {
		GitRemote(t, "example", "shop")
		return
	}
	repo := t.TempDir()
	Git(t, repo, "init", "--quiet")
	config := filepath.Join(repo, ".git", "config")
	before, err := os.ReadFile(config) //nolint:gosec // a file of the throwaway repository of this test
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "-test.run=^"+t.Name()+"$", "-test.count=1") //nolint:gosec // this test binary and the name of this test
	cmd.Env = append(os.Environ(), surroundingMarker+"=1",
		"GIT_DIR="+filepath.Join(repo, ".git"), "GIT_INDEX_FILE="+filepath.Join(repo, ".git", "index"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("the test started as a Git hook failed: %v\n%s", err, out)
	}
	if count := strings.TrimSpace(Git(t, repo, "rev-list", "--all", "--count")); count != "0" {
		t.Errorf("the test added %s commits to the surrounding repository", count)
	}
	after, err := os.ReadFile(config) //nolint:gosec // a file of the throwaway repository of this test
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("the test changed the config of the surrounding repository:\n%s", after)
	}
}
