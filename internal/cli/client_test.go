// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"net/http"
	"testing"
)

// Closing the idle connections of a shared transport can break a request of
// another client, so every client has a transport of its own.
func TestNewClientHasItsOwnTransport(t *testing.T) {
	t.Parallel()

	first := NewClient(Config{}, "test")
	second := NewClient(Config{}, "test")

	for _, c := range []*Client{first, second} {
		if c.http.Transport == nil {
			t.Fatal("Transport is nil, so the client uses http.DefaultTransport")
		}
		if c.http.Transport == http.DefaultTransport {
			t.Fatal("Transport is http.DefaultTransport")
		}
	}
	if first.http.Transport == second.http.Transport {
		t.Fatal("two clients share one transport")
	}
}
