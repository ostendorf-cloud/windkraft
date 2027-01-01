// SPDX-License-Identifier: Elastic-2.0

package host_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
)

const (
	privateList = "gh api user/repos?visibility=private&per_page=100&sort=pushed --jq .[] | [.full_name, .private] | @tsv"
	anyList     = "gh api user/repos?per_page=100&sort=pushed --jq .[] | [.full_name, .private] | @tsv"
)

func visibility(slug string) string {
	return "gh api repos/" + slug + " --jq [.private, .default_branch] | @tsv"
}

func TestCheckRepositoryAccessChoosesTheRepository(t *testing.T) {
	t.Parallel()
	private := checks.Output{Stdout: "true\tmain\n"}
	public := checks.Output{Stdout: "false\tmain\n"}
	tests := []struct {
		name    string
		allowed []string
		gh      program
		// want is the repository that is read, empty for none.
		want   string
		public bool
	}{
		{
			name: "a private repository of the allow list", allowed: []string{"o", "o/pub", "o/priv"},
			gh: program{visibility("o/pub"): public, visibility("o/priv"): private}, want: "o/priv",
		},
		{
			name: "a private repository of a listed owner", allowed: []string{"o/pub", "Acme"},
			gh:   program{visibility("o/pub"): public, privateList: {Stdout: "other/x\ttrue\nacme/shop\ttrue\n"}},
			want: "acme/shop",
		},
		{
			name: "a public repository of the allow list", allowed: []string{"o/pub"},
			gh:   program{visibility("o/pub"): public, privateList: {Stdout: "other/x\ttrue\n"}, anyList: {Stdout: "o/pub\tfalse\n"}},
			want: "o/pub", public: true,
		},
		{
			name: "any permitted repository", allowed: []string{"o"},
			gh:   program{privateList: {}, anyList: {Stdout: "other/x\tfalse\no/lib\tfalse\n"}},
			want: "o/lib", public: true,
		},
		{
			name: "an empty list permits all",
			gh:   program{privateList: {Stdout: "other/x\ttrue\n"}}, want: "other/x",
		},
		{
			name: "gh fails", allowed: []string{"o/priv"},
			gh: program{visibility("o/priv"): {ExitCode: 1}, privateList: {ExitCode: 1}},
		},
		{name: "nothing found", gh: program{privateList: {}, anyList: {}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var read []string
			got := host.CheckRepositoryAccess(context.Background(), tt.gh.exec, func(_ context.Context, url string) error {
				read = append(read, url)
				return nil
			}, tt.allowed)
			if len(got.Problems) != 0 {
				t.Fatalf("problems = %q", got.Problems)
			}
			if tt.want == "" {
				if len(read) != 0 || got.Read != "" || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "not proven") {
					t.Errorf("read %q, got %+v", read, got)
				}
				return
			}
			if want := []string{"https://github.com/" + tt.want + ".git", "git@github.com:" + tt.want + ".git"}; !slices.Equal(read, want) {
				t.Errorf("read %q, want %q", read, want)
			}
			if got.Read != "read the branches of "+tt.want+" over its HTTPS and its SSH address" {
				t.Errorf("Read = %q", got.Read)
			}
			if tt.public != (len(got.Warnings) == 1 && strings.Contains(got.Warnings[0], "is public")) || (!tt.public && len(got.Warnings) != 0) {
				t.Errorf("warnings = %q", got.Warnings)
			}
		})
	}
}

func TestCheckRepositoryAccessNamesTheFormThatFails(t *testing.T) {
	t.Parallel()
	gh := program{visibility("o/priv"): {Stdout: "true\tmain\n"}}
	tests := []struct {
		name  string
		fails []string
		want  [][]string
	}{
		{"HTTPS", []string{"https://"}, [][]string{{"o/priv", "HTTPS address https://github.com/o/priv.git", "gh auth setup-git"}}},
		{"SSH", []string{"git@"}, [][]string{{"o/priv", "SSH address git@github.com:o/priv.git", "insteadOf ssh://git@github.com/"}}},
		{"both", []string{"https://", "git@"}, [][]string{{"HTTPS address"}, {"SSH address"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := host.CheckRepositoryAccess(context.Background(), gh.exec, func(_ context.Context, url string) error {
				for _, prefix := range tt.fails {
					if strings.HasPrefix(url, prefix) {
						return errors.New("Host key verification failed.\nfatal: no access")
					}
				}
				return nil
			}, []string{"o/priv"})
			if got.Read != "" || len(got.Problems) != len(tt.want) {
				t.Fatalf("got %+v", got)
			}
			for i, parts := range tt.want {
				for _, part := range append(parts, "Host key verification failed. fatal: no access") {
					if !strings.Contains(got.Problems[i], part) {
						t.Errorf("problem %q lacks %q", got.Problems[i], part)
					}
				}
			}
		})
	}
}

func TestAccessCutsAtCharacters(t *testing.T) {
	t.Parallel()
	gh := program{visibility("o/priv"): {Stdout: "true\tmain\n"}}
	prefix := strings.Repeat("a", 399)
	got := host.CheckRepositoryAccess(t.Context(), gh.exec, func(context.Context, string) error { return errors.New(prefix + "é") }, []string{"o/priv"})
	if len(got.Problems) != 2 || !strings.Contains(got.Problems[0], ": "+prefix+".... What to do:") {
		t.Fatalf("got %q", got.Problems)
	}
}
