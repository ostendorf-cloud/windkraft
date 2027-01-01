// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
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
	p.input.PictureNote = "Before view omitted because the revision was missing."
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
		got, note, _ := p.open(t.Context(), existing, "feat: commit", "reviewed")
		if got != address || !strings.Contains(note, p.input.PictureNote) || !strings.Contains(note, "missing") || !strings.Contains(note, "different") || writes != 1 || confirmations != 1 {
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
	const slug = "example/shop"
	pr := publicationPR{Number: 1, Draft: true, State: "open", URL: "https://github.com/example/shop/pull/1"}
	pr.Head.Ref, pr.Head.SHA, pr.Head.Repo.FullName = "feat/example", strings.Repeat("a", 40), slug
	pr.Base.Ref, pr.Base.Repo.FullName = "main", slug
	p := publisher{input: wire.PublicationInput{Head: pr.Head.SHA}, repo: wire.Repository{Owner: "example", Name: "shop"}, start: &wire.Start{RepositoryURL: "https://github.com/" + slug, Branch: pr.Head.Ref, DefaultBranch: "main"}, confirm: func(context.Context) error { return errNotConfirmed }}
	p.exec = func(_ context.Context, _ string, args ...string) (checks.Output, error) {
		if len(args) != 2 || args[0] != "api" {
			t.Fatal("write lost its lease")
		}
		raw, err := json.Marshal([]publicationPR{pr})
		return checks.Output{Stdout: string(raw)}, err
	}
	if address, _, _ := p.open(t.Context(), pr, "fix: title", "body"); address != "" {
		t.Fatal("published despite losing the lease")
	}
}

func TestPublicationRechecksBeforeEditing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, title string
		retarget    bool
	}{
		{"retargeted", "Update", true},
		{"bad type", "update: change", false},
		{"bad scope", "fix(Bad Scope): change", false},
		{"long", "feat: " + strings.Repeat("x", 80), false},
		{"human", "feat(ui): preserve the human title", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const slug = "example/shop"
			const address = "https://github.com/example/shop/pull/12"
			p := publisher{input: wire.PublicationInput{Head: strings.Repeat("a", 40)}, repo: wire.Repository{Owner: "example", Name: "shop"}, start: &wire.Start{RepositoryURL: "https://github.com/" + slug, Branch: "feat/example", DefaultBranch: "main"}}
			pr := publicationPR{URL: address, Number: 12, Title: tc.title, Body: "old", Draft: true, State: "open"}
			pr.Head.Ref, pr.Head.SHA, pr.Head.Repo.FullName = p.start.Branch, p.input.Head, slug
			pr.Base.Ref, pr.Base.Repo.FullName = "main", slug
			p.confirm = func(context.Context) error { return nil }
			p.exec = func(_ context.Context, name string, args ...string) (checks.Output, error) {
				if name != "gh" {
					t.Fatal(name)
				}
				switch {
				case slices.Equal(args, []string{"api", "repos/example/shop/pulls?state=open&head=example%3Afeat%2Fexample"}):
					raw, err := json.Marshal([]publicationPR{pr})
					return checks.Output{Stdout: string(raw)}, err
				case slices.Equal(args, []string{"pr", "ready", address}):
					pr.Draft = false
					if tc.retarget {
						pr.Base.Ref = "other"
					}
				case slices.Equal(args, []string{"api", "--method", "PATCH", "repos/example/shop/pulls/12", "-f", "body=reviewed", "-f", "title=fix: correct title"}):
					if pr.Body == "reviewed" {
						t.Fatal("replayed a successful update")
					}
					pr.Title, pr.Body = "fix: correct title", "reviewed"
					return checks.Output{ExitCode: 1}, nil
				case slices.Equal(args, []string{"api", "--method", "PATCH", "repos/example/shop/pulls/12", "-f", "body=reviewed"}):
					pr.Body = "reviewed"
				default:
					t.Fatalf("unexpected command %q", args)
				}
				return checks.Output{}, nil
			}
			got, _, _ := p.open(t.Context(), pr, "fix: correct title", "reviewed")
			if tc.retarget {
				if got != "" || pr.Body != "old" || pr.Title != tc.title {
					t.Fatal("edited a retargeted pull request")
				}
				return
			}
			want := "fix: correct title"
			if tc.name == "human" {
				want = tc.title
			}
			if got != address || pr.Title != want || pr.Body != "reviewed" || pr.Draft {
				t.Fatalf("unexpected result %+v", pr)
			}
			got, _, _ = p.open(t.Context(), pr, "fix: correct title", "reviewed")
			if got != address {
				t.Fatal("could not resume after a write")
			}
		})
	}
}

func TestPublicationPicturesRequireInspectedBytesAndAvoidDuplicates(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	task, err := ws.TaskDir(id)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(task, "pictures")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\npublic")
	file := filepath.Join(dir, "view.png")
	if err := os.WriteFile(file, png, 0o600); err != nil {
		t.Fatal(err)
	}
	pic := wire.PublicationPicture{Name: "view.png", Caption: "Test data", SHA256: fmt.Sprintf("%x", sha256.Sum256(png))}
	const slug = "example/shop"
	pr := publicationPR{Number: 7, URL: "https://github.com/example/shop/pull/7", State: "open"}
	pr.Head.Ref, pr.Head.SHA, pr.Head.Repo.FullName = "fix/example", strings.Repeat("a", 40), slug
	pr.Base.Ref, pr.Base.Repo.FullName = "main", slug
	p := publisher{start: &wire.Start{TaskID: id, Branch: pr.Head.Ref, DefaultBranch: "main", RepositoryURL: "https://github.com/" + slug}, repo: wire.Repository{Owner: "example", Name: "shop"}, input: wire.PublicationInput{Head: pr.Head.SHA, Attachments: []wire.PublicationPicture{pic}}, confirm: func(context.Context) error { return nil }}
	var body string
	p.exec = func(_ context.Context, name string, args ...string) (checks.Output, error) {
		if name != "gh" {
			t.Fatal(name)
		}
		switch {
		case slices.Equal(args, []string{"api", "repos/example/shop/issues/7/comments?per_page=100"}):
			return checks.Output{Stdout: fmt.Sprintf(`[{"body":%q}]`, body)}, nil
		case slices.Equal(args, []string{"api", "repos/example/shop/pulls?state=open&head=example%3Afix%2Fexample"}):
			raw, err := json.Marshal([]publicationPR{pr})
			return checks.Output{Stdout: string(raw)}, err
		case len(args) >= 7 && args[1] == "comment" && args[2] == pr.URL && args[5] == "--attach":
			if body == "" {
				if len(args) != 9 || !strings.Contains(args[6], "view.png#Test data") || !strings.Contains(args[8], "other.png#Second") {
					t.Fatal("unexpected picture batch")
				}
			} else if len(args) != 7 || !strings.Contains(args[6], "other.png#Second") {
				t.Fatal("retried the successful attachment")
			}
			_, alt, _ := strings.Cut(args[6], "#")
			body += args[4] + "\n![" + alt + "](https://github.com/user-attachments/assets/test-1)\n"
			return checks.Output{ExitCode: 1}, nil
		default:
			t.Fatalf("unexpected call %q", args)
		}
		return checks.Output{}, nil
	}
	if err := os.WriteFile(file, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if note := p.attachPictures(t.Context(), ws, pr); !strings.Contains(note, "omitted") || body != "" {
		t.Fatal("uploaded changed bytes")
	}
	if err := os.WriteFile(file, png, 0o600); err != nil {
		t.Fatal(err)
	}
	duplicate := pic
	duplicate.Name = "copy.png"
	if err := os.WriteFile(filepath.Join(dir, duplicate.Name), png, 0o600); err != nil {
		t.Fatal(err)
	}
	second := append([]byte(string(png)), 1)
	if err := os.WriteFile(filepath.Join(dir, "other.png"), second, 0o600); err != nil {
		t.Fatal(err)
	}
	other := wire.PublicationPicture{Name: "other.png", Caption: "Second", SHA256: fmt.Sprintf("%x", sha256.Sum256(second))}
	p.input.Attachments = append(p.input.Attachments, duplicate, other)
	if note := p.attachPictures(t.Context(), ws, pr); !strings.Contains(note, "omitted") || !strings.Contains(body, other.SHA256) {
		t.Fatal("partial upload counted as complete")
	}
	if note := p.attachPictures(t.Context(), ws, pr); !strings.Contains(note, "Posted") || !strings.Contains(body, pic.SHA256) {
		t.Fatal("lost the published comment")
	}
	if note := p.attachPictures(t.Context(), ws, pr); !strings.Contains(note, "already posted") {
		t.Fatal("failed to recognize the earlier picture")
	}
}

// CheckPictureUpload exercises the publisher from the external boxed runner tests.
func CheckPictureUpload(t *testing.T, ws *workspace.Workspace, id uuid.UUID, pic wire.PublicationPicture, want string) {
	t.Helper()
	const slug = "example/shop"
	pr := publicationPR{Number: 7, URL: "https://github.com/example/shop/pull/7", State: "open"}
	pr.Head.Ref, pr.Head.SHA, pr.Head.Repo.FullName = "fix/example", strings.Repeat("a", 40), slug
	pr.Base.Ref, pr.Base.Repo.FullName = "main", slug
	p := publisher{start: &wire.Start{TaskID: id, Branch: pr.Head.Ref, DefaultBranch: "main", RepositoryURL: "https://github.com/" + slug}, repo: wire.Repository{Owner: "example", Name: "shop"}, input: wire.PublicationInput{Head: pr.Head.SHA, Attachments: []wire.PublicationPicture{pic}}, confirm: func(context.Context) error { return nil }}
	var body string
	p.exec = func(_ context.Context, name string, args ...string) (checks.Output, error) {
		switch {
		case args[0] == "api" && strings.Contains(args[1], "/comments"):
			return checks.Output{Stdout: fmt.Sprintf(`[{"body":%q}]`, body)}, nil
		case args[0] == "api" && strings.Contains(args[1], "/pulls?"):
			raw, err := json.Marshal([]publicationPR{pr})
			return checks.Output{Stdout: string(raw)}, err
		case args[0] == "pr" && args[1] == "comment" && len(args) == 7 && body == "":
			file, alt, _ := strings.Cut(args[6], "#")
			rel, err := filepath.Rel(ws.Root(), file)
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(ws.Root())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			data, err := root.ReadFile(rel)
			if err != nil || string(data) != want {
				t.Fatalf("upload %q %v", data, err)
			}
			t.Logf("%s inspected %s uploaded %x", pic.Name, pic.SHA256, sha256.Sum256(data))
			body = args[4] + "\n![" + alt + "](https://github.com/user-attachments/assets/test-1)"
			return checks.Output{}, nil
		default:
			t.Fatalf("unexpected %s %q", name, args)
			return checks.Output{}, nil
		}
	}
	for _, wantNote := range []string{"Posted", "already posted"} {
		if note := p.attachPictures(t.Context(), ws, pr); !strings.Contains(note, wantNote) {
			t.Fatal(note)
		}
	}
}
