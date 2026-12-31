// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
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

func id(n int) uuid.UUID {
	return uuid.MustParse("0192f0a0-0000-7000-8000-" + strings.Repeat("0", 9) + strconv.Itoa(100+n))
}

// newClient returns a client of a test server that runs h. The function returns the requests
// the server got so far.
func newClient(t *testing.T, h http.HandlerFunc) (*Client, func() []string) {
	t.Helper()
	var (
		mu   sync.Mutex
		seen []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewClient(Config{Server: srv.URL, Token: "wkp_x"}, "test"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

func TestNewClientRecordsConcurrentRequests(t *testing.T) {
	c, seen := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := c.do(context.Background(), http.MethodGet, "/instance", nil, nil, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := len(seen()); got != 20 {
		t.Errorf("recorded %d requests, want 20", got)
	}
}

func TestAccountNameErrorDetail(t *testing.T) {
	t.Parallel()
	detail := "Choose another one."
	for _, tc := range []struct {
		name   string
		code   gen.FieldErrorCode
		detail *string
		want   string
	}{
		{"history", gen.NameInHistory, &detail, "name_in_history. Choose another one."},
		{"missing", gen.NameInHistory, nil, "name_in_history"},
		{"empty", gen.NameInHistory, new(string), "name_in_history"},
		{"duplicate", gen.NotUnique, &detail, "not_unique"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &ProblemError{Status: 400, Code: gen.ValidationFailed, Title: "Invalid", Fields: []gen.FieldError{{Field: "name", Code: tc.code, Detail: tc.detail}}}
			if got, want := p.Error(), "the server answered 400 validation_failed: Invalid; name: "+tc.want; got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}
