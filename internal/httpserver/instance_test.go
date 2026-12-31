// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

// TestGetInstance proves the label is answered without a session and without
// the database.
func TestGetInstance(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		instance config.Instance
		want     string
	}{
		"with a label":    {config.Instance{Label: "stage", Color: "orange"}, `{"color":"orange","label":"stage"}`},
		"without a label": {config.Instance{}, `{"color":null,"label":null}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := &noDB{}
			svc, err := auth.New(auth.Options{Config: config.Auth{}, Origin: testOrigin, DB: db})
			if err != nil {
				t.Fatalf("auth.New: %v", err)
			}
			h, err := httpserver.New(httpserver.Options{
				Logger:         slog.New(slog.DiscardHandler),
				Metrics:        httpserver.NewMetrics(),
				AllowedOrigins: []string{testOrigin},
				AllowedHosts:   []string{testHost},
				API:            &httpserver.API{Server: httpserver.Server{Auth: svc, Instance: tc.instance, ServerVersion: "1.2.3"}},
				Sessions:       svc,
			})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			rec := do(h, http.MethodGet, "/v1/instance", nil, nil)
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != tc.want {
				t.Errorf("GET /v1/instance = %d %s, want 200 %s", rec.Code, got, tc.want)
			}
			if db.calls != 0 {
				t.Errorf("the database was used %d times", db.calls)
			}
		})
	}
}
