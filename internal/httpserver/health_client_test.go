// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

type brokenTransport struct{}

func (brokenTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("the shared transport was used")
}

// Others use the shared transport of the process and close its connections, for example every
// httptest server that closes. The health check must not depend on it.
//
// Not parallel: it replaces the shared transport, and parallel tests wait meanwhile.
func TestHealthcheckHasItsOwnConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	shared := http.DefaultTransport
	http.DefaultTransport = brokenTransport{}
	t.Cleanup(func() { http.DefaultTransport = shared })
	if err := httpserver.Healthcheck(t.Context(), strings.TrimPrefix(srv.URL, "http://")); err != nil {
		t.Errorf("Healthcheck: %v", err)
	}
}
