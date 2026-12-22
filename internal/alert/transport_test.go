// SPDX-License-Identifier: Elastic-2.0

package alert

import (
	"net/http"
	"testing"
)

// Closing the idle connections of a shared transport can break a post of
// another sender, so every sender has a transport of its own.
func TestNewHasItsOwnTransport(t *testing.T) {
	t.Parallel()

	first := New(Options{})
	second := New(Options{})

	for _, s := range []*Sender{first, second} {
		if s.client.Transport == nil {
			t.Fatal("Transport is nil, so the sender uses http.DefaultTransport")
		}
		if s.client.Transport == http.DefaultTransport {
			t.Fatal("Transport is http.DefaultTransport")
		}
	}
	if first.client.Transport == second.client.Transport {
		t.Fatal("two senders share one transport")
	}
}
