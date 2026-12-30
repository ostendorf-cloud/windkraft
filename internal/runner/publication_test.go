// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestPublicationKeepsDraftAndAddsOnlyExactLabels(t *testing.T) {
	t.Parallel()
	const slug = "example/shop"
	const address = "https://github.com/example/shop/pull/12"
	p := publisher{input: wire.PublicationInput{Head: strings.Repeat("a", 40), Draft: true, Labels: []string{"approved", "missing", "different"}}, repo: wire.Repository{Owner: "example", Name: "shop"}, start: &wire.Start{RepositoryURL: "https://github.com/" + slug, Branch: "feat/example", DefaultBranch: "main"}}
	pr := publicationPR{URL: address, Number: 12, Title: "feat: human title", Body: "reviewed", Draft: true, State: "open"}
	pr.Head.Ref, pr.Head.SHA, pr.Head.Repo.FullName = p.start.Branch, p.input.Head, slug
	pr.Base.Ref, pr.Base.Repo.FullName = "main", slug
	pr.Labels = []struct{ Name string }{{"original"}}
	writes, confirmations := 0, 0
	p.confirm = func(context.Context) error { confirmations++; return nil }
	p.exec = func(_ context.Context, name string, args ...string) (checks.Output, error) {
		if name != "gh" {
			t.Fatalf("unexpected command %s", name)
		}
		switch {
		case slices.Equal(args, []string{"api", "repos/example/shop/pulls?state=open&head=example%3Afeat%2Fexample"}):
			raw, err := json.Marshal([]publicationPR{pr})
			return checks.Output{Stdout: string(raw)}, err
		case slices.Equal(args, []string{"api", "repos/example/shop/labels/approved"}):
			return checks.Output{Stdout: `{"name":"approved"}`}, nil
		case slices.Equal(args, []string{"api", "repos/example/shop/labels/missing"}):
			return checks.Output{ExitCode: 1}, nil
		case slices.Equal(args, []string{"api", "repos/example/shop/labels/different"}):
			return checks.Output{Stdout: `{"name":"DIFFERENT"}`}, nil
		case slices.Equal(args, []string{"api", "--method", "POST", "repos/example/shop/issues/12/labels", "-f", "labels[]=approved"}):
			writes++
			if confirmations != writes {
				t.Fatal("write without confirmation")
			}
			pr.Labels = append(pr.Labels, struct{ Name string }{"approved"})
		default:
			t.Fatalf("unexpected gh arguments %q", args)
		}
		return checks.Output{}, nil
	}
	for range 2 {
		existing, err := p.lookup(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		got, note := p.open(t.Context(), existing, "feat: commit", "reviewed")
		if got != address || !strings.Contains(note, "missing") || !strings.Contains(note, "different") || writes != 1 || confirmations != 1 {
			t.Fatalf("address %s, comment %s, writes %d", got, note, writes)
		}
	}
	pr.Base.Ref = "other"
	if _, err := p.lookup(t.Context()); err == nil {
		t.Fatal("accepted wrong base")
	}
	pr.Base.Ref = "main"
	pr.Head.Repo.FullName = "fork/shop"
	if _, err := p.lookup(t.Context()); err == nil {
		t.Fatal("accepted wrong head owner")
	}
}

func TestPublicationDeniedBeforePromotion(t *testing.T) {
	t.Parallel()
	p := publisher{confirm: func(context.Context) error { return errNotConfirmed }}
	if address, _ := p.open(t.Context(), publicationPR{Number: 1, Draft: true}, "title", "body"); address != "" {
		t.Fatal("published despite losing the lease")
	}
}
