// SPDX-License-Identifier: Elastic-2.0

package runner

import "testing"

// The table never reads the real environment: CI or a runner may itself be a pod.
func TestPlatformOf(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		goos, kubernetes, release string
		read                      bool
		want                      string
	}{
		"kubernetes":                 {"linux", "10.0.0.1", "6.8.0-generic", true, "kubernetes"},
		"kubernetes on a wsl kernel": {"linux", "10.0.0.1", "5.15.0-microsoft-standard-WSL2", true, "kubernetes"},
		"kubernetes without release": {"linux", "10.0.0.1", "", false, "kubernetes"},
		"wsl":                        {"linux", "", "5.15.0-microsoft-standard-WSL2", true, "wsl"},
		"wsl in upper case":          {"linux", "", "4.4.0-19041-Microsoft", true, "wsl"},
		"linux":                      {"linux", "", "6.8.0-generic", true, "linux"},
		"linux without release":      {"linux", "", "", false, ""},
		"darwin":                     {"darwin", "", "", false, ""},
		"windows":                    {"windows", "", "", false, ""},
		"darwin with the variable":   {"darwin", "10.0.0.1", "", false, ""},
	} {
		if got := platformOf(c.goos, c.kubernetes, c.release, c.read); got != c.want {
			t.Errorf("%s: platformOf = %q, want %q", name, got, c.want)
		}
	}
}
