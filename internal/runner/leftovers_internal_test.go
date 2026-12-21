// SPDX-License-Identifier: Elastic-2.0

package runner

import "testing"

func TestMarkerMatch(t *testing.T) {
	t.Parallel()
	const id = "7b0e3d2a-0000-4000-8000-000000000001"
	tests := []struct {
		name    string
		environ string
		want    bool
	}{
		{"exact", "PATH=/bin\x00WK_RUN_ID=" + id + "\x00HOME=/x\x00", true},
		{"last entry without a NUL", "PATH=/bin\x00WK_RUN_ID=" + id, true},
		{"suffix on the value", "WK_RUN_ID=" + id + "x\x00", false},
		{"prefix on the value", "WK_RUN_ID=x" + id + "\x00", false},
		{"prefix on the name", "XWK_RUN_ID=" + id + "\x00", false},
		{"inside another value", "OTHER=WK_RUN_ID=" + id + "\x00", false},
		{"an entry without =", "WK_RUN_ID\x00" + id + "\x00", false},
		{"another run", "WK_RUN_ID=7b0e3d2a-0000-4000-8000-000000000002\x00", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, got := markerMatch([]byte(tt.environ), []string{"other", id}); got != tt.want {
				t.Errorf("markerMatch = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSharedServicesAreKept(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"gpg-agent", "keyboxd", "dirmngr", "scdaemon", "ssh-agent"} {
		if !isSharedService(name) {
			t.Errorf("%s is not kept", name)
		}
	}
	for _, name := range []string{"postgres", "node", "gpg-agent2", ""} {
		if isSharedService(name) {
			t.Errorf("%s is kept", name)
		}
	}
}
