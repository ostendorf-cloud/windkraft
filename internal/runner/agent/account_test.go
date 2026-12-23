// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The names are written out: each one signs a program in, or says where its login is, so a name that
// leaves the list of an adapter has to fail here.
func TestAFurtherAccountGetsNoLoginVariableOfTheService(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		adapter Adapter
		set     []string
		removed string
		kept    string
	}{
		"claude": {
			Claude{Dir: "/a"},
			[]string{"CLAUDE_CONFIG_DIR=/a", "ANTHROPIC_CONFIG_DIR=" + filepath.Join("/a", "anthropic")},
			`ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN ANTHROPIC_AWS_API_KEY ANTHROPIC_CONFIG_DIR ANTHROPIC_CUSTOM_HEADERS
			ANTHROPIC_FEDERATION_RULE_ID ANTHROPIC_FOUNDRY_API_KEY ANTHROPIC_FOUNDRY_AUTH_TOKEN ANTHROPIC_IDENTITY_TOKEN
			ANTHROPIC_IDENTITY_TOKEN_FILE ANTHROPIC_ORGANIZATION_ID ANTHROPIC_PROFILE ANTHROPIC_UNIX_SOCKET
			ANTHROPIC_WORKSPACE_ID CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR CLAUDE_CODE_GATEWAY_TOKEN_FILE_DESCRIPTOR
			CLAUDE_CODE_HFI_BEARER_TOKEN CLAUDE_CODE_HOST_CREDS_FILE CLAUDE_CODE_OAUTH_REFRESH_TOKEN
			CLAUDE_CODE_OAUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR CLAUDE_CODE_SESSIONS_OAUTH_TOKEN
			CLAUDE_CODE_SESSION_ACCESS_TOKEN CLAUDE_CODE_WEBSOCKET_AUTH_FILE_DESCRIPTOR CLAUDE_CODE_USE_ANTHROPIC_AWS
			CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_FOUNDRY
			CLAUDE_CODE_USE_GATEWAY_AUTH CLAUDE_CODE_USE_MANTLE CLAUDE_CODE_USE_VERTEX CLAUDE_SECURESTORAGE_CONFIG_DIR`,
			"ANTHROPIC_BASE_URL",
		},
		"codex": {
			Codex{Dir: "/a"},
			[]string{"CODEX_HOME=/a"},
			`CODEX_ACCESS_TOKEN CODEX_API_KEY OPENAI_API_KEY OPENAI_FEDERATION_RULE_ID OPENAI_IDENTITY_TOKEN_FILE
			OPENAI_IDENTITY_TOKEN_SOURCE OPENAI_SPIFFE_AUDIENCE OPENAI_WORKLOAD_IDENTITY_CONTEXT`,
			"OPENAI_BASE_URL",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := []string{c.kept + "=kept"}
			for _, v := range strings.Fields(c.removed) {
				env = append(env, v+"=of-the-service")
			}
			got := c.adapter.(LoginEnv).LoginEnv(env)
			if want := append([]string{c.kept + "=kept"}, c.set...); !slices.Equal(got, want) {
				t.Errorf("env = %v, want %v", got, want)
			}
		})
	}
}

// An access token is no API key: the kind of the default login keeps its meaning.
func TestTheKeyVariablesOfCodexStayTheTwoKeys(t *testing.T) {
	t.Parallel()
	if want := []string{"OPENAI_API_KEY", "CODEX_API_KEY"}; !slices.Equal(codexKeys, want) {
		t.Errorf("codexKeys = %v, want %v", codexKeys, want)
	}
}

func TestTheDefaultLoginKeepsItsEnvironment(t *testing.T) {
	t.Parallel()
	env := []string{"ANTHROPIC_CONFIG_DIR=/profiles", "CLAUDE_SECURESTORAGE_CONFIG_DIR=/store"}
	if got := (Claude{}).LoginEnv(slices.Clone(env)); !slices.Equal(got, env) {
		t.Errorf("env = %v, want %v", got, env)
	}
}

// The box of a run mounts what BoxFiles names: for a further account its own
// login, and with it what it links from the default directory.
func TestBoxFilesOfAFurtherAccount(t *testing.T) {
	t.Parallel()
	home := filepath.FromSlash("/home/u")
	env := func(string) string { return "" }
	for _, tc := range []struct {
		adapter Boxed
		login   string
		shared  string
	}{
		{Claude{Dir: filepath.Join(home, "work")}, ".credentials.json", ".claude/settings.json"},
		{Codex{Dir: filepath.Join(home, "work")}, "auth.json", ".codex/config.toml"},
	} {
		files := tc.adapter.BoxFiles(home, env)
		dir := filepath.Join(home, "work")
		if want := []string{filepath.Join(dir, tc.login)}; !slices.Equal(files.Login, want) {
			t.Errorf("login = %v, want %v", files.Login, want)
		}
		if !slices.Equal(files.State, []string{dir}) {
			t.Errorf("state = %v, want %s", files.State, dir)
		}
		for _, path := range []string{filepath.Join(dir, filepath.Base(tc.shared)), filepath.Join(home, filepath.FromSlash(tc.shared))} {
			if !slices.Contains(files.Read, path) {
				t.Errorf("read = %v, want %s in it", files.Read, path)
			}
		}
	}
}
