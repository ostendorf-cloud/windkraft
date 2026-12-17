// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"net/http"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func TestRoutesNeedAMethodAndAPath(t *testing.T) {
	t.Parallel()
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, pattern := range []string{"/api/v1/x", "api/v1/x", "GET api/v1/x", "get /api/v1/x", "GET  /api/v1/x", "GET /api v1", "", "GET"} {
		_, err := httpserver.New(httpserver.Options{
			Sessions: allowAll{}, Routes: []httpserver.Route{{Pattern: pattern, Handler: ok}},
		})
		if err == nil {
			t.Errorf("pattern %q was accepted", pattern)
		}
	}
	if _, err := httpserver.New(httpserver.Options{
		Sessions: allowAll{}, Routes: []httpserver.Route{{Pattern: "GET /api/v1/x", Handler: nil}},
	}); err == nil {
		t.Error("a route without a handler was accepted")
	}
	if _, err := httpserver.New(httpserver.Options{
		Sessions: allowAll{}, Routes: []httpserver.Route{{Pattern: "GET /api/v1/x/{id}", Handler: ok}},
	}); err != nil {
		t.Errorf("a valid route was refused: %v", err)
	}
}
