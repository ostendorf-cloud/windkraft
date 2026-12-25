// SPDX-License-Identifier: Elastic-2.0

package apitest

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// request calls the fake and returns the status.
func request(t *testing.T, f *Fake, method, path string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, f.URL+"/v1"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A redirect of the API is an answer of its own.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if _, err := io.Copy(io.Discard, res.Body); err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode
}

func TestEveryOperationGetsAnAnswer(t *testing.T) {
	t.Parallel()
	f := New(t)
	parameters := regexp.MustCompile(`\{[^}]+\}`)
	seen := 0
	for _, r := range f.routes {
		path := ""
		for _, segment := range r.segments[1:] {
			path += "/" + parameters.ReplaceAllString(segment, ID)
		}
		if status := request(t, f, r.method, path); status == http.StatusNotFound {
			t.Errorf("%s: %s %s answers 404", r.op.OperationID, r.method, path)
		}
		if diff := cmp.Diff(map[string]bool{r.op.OperationID: true}, f.Take()); diff != "" {
			t.Errorf("%s %s records (-want +got):\n%s", r.method, path, diff)
		}
		seen++
	}
	if want := len(Operations(t)); seen == 0 || seen != want {
		t.Errorf("called %d operations of %d", seen, want)
	}
}

func TestFixedSegmentBeatsParameter(t *testing.T) {
	t.Parallel()
	f := New(t)
	request(t, f, http.MethodGet, "/tasks/similar")
	if diff := cmp.Diff(map[string]bool{"listSimilarTasks": true}, f.Take()); diff != "" {
		t.Errorf("recorded (-want +got):\n%s", diff)
	}
}
