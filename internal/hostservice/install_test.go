// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestEnrollKeepsATokenThatStillCounts(t *testing.T) {
	t.Parallel()
	exchanges := 0
	valid := "wkh_0123456789012345678901234567890123456789012"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/host-enrollments" {
			exchanges++
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"host_id":"0192f0a0-0000-7000-8000-000000000001","token":"`+valid+`"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+valid {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusUpgradeRequired)
	}))
	t.Cleanup(srv.Close)

	var calls []string
	in := Install{Root: t.TempDir(), Systemctl: func(_ context.Context, args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}}
	command := "wke_0123456789012345678901234567890123456789012"
	for range 2 {
		if err := in.Enroll(t.Context(), srv.URL+"/", command); err != nil {
			t.Fatal(err)
		}
	}
	if exchanges != 1 {
		t.Errorf("exchanges = %d", exchanges)
	}
	info, err := os.Stat(in.path(ConfigDir + "/token"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("token file: %v, %v", info, err)
	}
	if dir, err := os.Stat(in.path(ConfigDir)); err != nil || dir.Mode().Perm() != 0o700 {
		t.Errorf("config folder: %v, %v", dir, err)
	}
	if len(calls) != 6 || calls[2] != "restart "+UnitName {
		t.Errorf("systemctl = %v", calls)
	}

	if err := in.Uninstall(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{UnitPath, ConfigDir, OptDir} {
		if _, err := os.Stat(in.path(p)); err == nil {
			t.Errorf("%s is left", p)
		}
	}
}

func TestEnrollRefusesAWebsocketAddress(t *testing.T) {
	in := Install{Root: t.TempDir(), Systemctl: func(context.Context, ...string) error { return nil }}
	for _, server := range []string{"ws://127.0.0.1:1", "wss://api.example.com"} {
		if err := in.Enroll(t.Context(), server, "no token"); err == nil || !strings.Contains(err.Error(), "is not https") {
			t.Errorf("%s: %v", server, err)
		}
	}
}
