// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

func TestRoutesNeedAMethodAndAPath(t *testing.T) {
	t.Parallel()
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, pattern := range []string{"/v1/x", "api/v1/x", "GET api/v1/x", "get /v1/x", "GET  /v1/x", "GET /api v1", "", "GET"} {
		_, err := httpserver.New(httpserver.Options{
			API: &httpserver.API{}, Sessions: allowAll{}, Routes: []httpserver.Route{{Pattern: pattern, Handler: ok}},
		})
		if err == nil || err.Error() != fmt.Sprintf(`httpserver: route %q needs a handler and a pattern like "GET /v1/path"`, pattern) {
			t.Errorf("pattern %q: unexpected error %v", pattern, err)
		}
	}
	if _, err := httpserver.New(httpserver.Options{
		API: &httpserver.API{}, Sessions: allowAll{}, Routes: []httpserver.Route{{Pattern: "GET /v1/x", Handler: nil}},
	}); err == nil || err.Error() != `httpserver: route "GET /v1/x" needs a handler and a pattern like "GET /v1/path"` {
		t.Errorf("missing route handler: unexpected error %v", err)
	}
	if _, err := httpserver.New(httpserver.Options{
		API: &httpserver.API{}, Sessions: allowAll{}, Routes: []httpserver.Route{{Pattern: "GET /v1/x/{id}", Handler: ok}},
	}); err != nil {
		t.Errorf("a valid route was refused: %v", err)
	}
}
