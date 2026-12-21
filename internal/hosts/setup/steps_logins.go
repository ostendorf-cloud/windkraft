// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"
)

// The files of the logins.
const (
	gitconfigPath     = homeDir + "/.gitconfig"
	signingKeyPath    = homeDir + "/.ssh/signing_key"
	allowedSignersDir = homeDir + "/.config/git"
	allowedSigners    = allowedSignersDir + "/allowed_signers"
	ghDir             = homeDir + "/.config/gh"
	ghHosts           = ghDir + "/hosts.yml"
	claudeDir         = homeDir + "/.claude"
	claudeSettings    = claudeDir + "/settings.json"
	claudeJSON        = homeDir + "/.claude.json"
	claudeEnvPath     = configDir + "/claude.env"
	miseEnvPath       = configDir + "/mise.env"
)

// noExtraUsage hides the command that buys usage beyond the limits of a plan.
// It does not forbid the overage: that is a setting of the account at the vendor.
const noExtraUsage = "DISABLE_EXTRA_USAGE_COMMAND=1"

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// loginFile is one file of the logins.
type loginFile struct {
	path, mode, owner string
	// dir is made before the file.
	dir string
	// content is nil when the form gives nothing and the file stays as it is.
	content []byte
	// force marks a file the setup cannot compare: it is written whenever the form gives it.
	force bool
	// keep marks a file that the setup makes only when it is missing, unless the form gives it.
	keepIfExists bool
}

// publicLine is the line of allowed_signers for a private key.
func publicLine(email, privateKey string) (string, error) {
	k, err := ssh.ParseRawPrivateKey([]byte(privateKey))
	if err != nil {
		return "", errors.New("the signing key is not an OpenSSH private key without a passphrase")
	}
	signer, err := ssh.NewSignerFromKey(k)
	if err != nil {
		return "", errors.New("the signing key is not usable")
	}
	principal := email
	if principal == "" {
		principal = "*"
	}
	return principal + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + "\n", nil
}

func keyValueLines(block string, extra ...string) []byte {
	var lines []string
	for l := range strings.SplitSeq(block, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	lines = append(lines, extra...)
	if len(lines) == 0 {
		return []byte{}
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func (st *state) gitconfig() []byte {
	b := st.body
	if str(b.GitName) == "" && str(b.GitEmail) == "" && str(b.SigningKey) == "" && str(b.GhToken) == "" {
		return nil
	}
	var s strings.Builder
	if str(b.GitName) != "" || str(b.GitEmail) != "" {
		s.WriteString("[user]\n")
		if n := str(b.GitName); n != "" {
			fmt.Fprintf(&s, "\tname = %s\n", gitQuote(n))
		}
		if e := str(b.GitEmail); e != "" {
			fmt.Fprintf(&s, "\temail = %s\n", gitQuote(e))
		}
		if str(b.SigningKey) != "" {
			fmt.Fprintf(&s, "\tsigningkey = %s\n", signingKeyPath)
		}
	}
	if str(b.SigningKey) != "" {
		fmt.Fprintf(&s, "[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tallowedSignersFile = %s\n[commit]\n\tgpgsign = true\n", allowedSigners)
	}
	if str(b.GhToken) != "" {
		// What `gh auth setup-git` writes, so a second run of it changes nothing.
		for _, h := range []string{"https://github.com", "https://gist.github.com"} {
			fmt.Fprintf(&s, "[credential %q]\n\thelper =\n\thelper = !/usr/bin/gh auth git-credential\n", h)
		}
	}
	return []byte(s.String())
}

func gitQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ").Replace(s) + `"`
}

// claudeSettingsContent merges the form with what the setup needs.
func (st *state) claudeSettingsContent() ([]byte, error) {
	m := map[string]any{}
	if raw := str(st.body.ClaudeSettings); raw != "" {
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, errors.New("the Claude settings are not a JSON object")
		}
	}
	// A run must meet no dialog: the bypass mode asks for a confirmation once otherwise.
	m["skipDangerousModePermissionPrompt"] = true
	if st.body.Plugins != nil && len(*st.body.Plugins) > 0 {
		markets, _ := m["extraKnownMarketplaces"].(map[string]any)
		if markets == nil {
			markets = map[string]any{}
		}
		enabled, _ := m["enabledPlugins"].(map[string]any)
		if enabled == nil {
			enabled = map[string]any{}
		}
		for _, p := range *st.body.Plugins {
			name := p.Plugin[strings.IndexByte(p.Plugin, '@')+1:]
			markets[name] = map[string]any{"source": map[string]any{"source": "github", "repo": p.Marketplace, "ref": p.Ref}}
			enabled[p.Plugin] = true
		}
		m["extraKnownMarketplaces"], m["enabledPlugins"] = markets, enabled
	}
	return marshalSorted(m)
}

// claudeJSONContent merges the form with the trust of the work directory.
func (st *state) claudeJSONContent() ([]byte, error) {
	m := map[string]any{}
	if raw := str(st.body.ClaudeJson); raw != "" {
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, errors.New("the Claude JSON is not a JSON object")
		}
	}
	m["hasCompletedOnboarding"] = true
	projects, _ := m["projects"].(map[string]any)
	if projects == nil {
		projects = map[string]any{}
	}
	entry, _ := projects[workDir].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
	}
	// Trust the folder that holds the worktrees, so the start meets no trust dialog.
	entry["hasTrustDialogAccepted"] = true
	projects[workDir] = entry
	m["projects"] = projects
	return marshalSorted(m)
}

func marshalSorted(m map[string]any) ([]byte, error) {
	out, err := json.MarshalIndent(m, "", "  ") // encoding/json sorts the keys of a map
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func (st *state) loginFiles() ([]loginFile, error) {
	b := st.body
	files := []loginFile{
		{path: gitconfigPath, mode: "0600", owner: runnerUser, dir: homeDir, content: st.gitconfig()},
	}
	if key := str(b.SigningKey); key != "" {
		line, err := publicLine(str(b.GitEmail), key)
		if err != nil {
			return nil, err
		}
		files = append(files,
			loginFile{path: signingKeyPath, mode: "0600", owner: runnerUser, dir: homeDir + "/.ssh", content: []byte(key + "\n")},
			loginFile{path: allowedSigners, mode: "0600", owner: runnerUser, dir: allowedSignersDir, content: []byte(line)})
	}
	if t := str(b.GhToken); t != "" {
		files = append(files, loginFile{
			path: ghHosts, mode: "0600", owner: runnerUser, dir: ghDir,
			content: fmt.Appendf(nil, "github.com:\n    oauth_token: %s\n    git_protocol: https\n", t),
		})
	}
	settings, err := st.claudeSettingsContent()
	if err != nil {
		return nil, err
	}
	claude, err := st.claudeJSONContent()
	if err != nil {
		return nil, err
	}
	files = append(files,
		loginFile{path: claudeEnvPath, mode: "0600", owner: runnerUser, content: keyValueLines(str(b.ClaudeEnv), noExtraUsage)},
		loginFile{path: miseEnvPath, mode: "0600", owner: runnerUser, content: keyValueLines(str(b.MiseEnv)), keepIfExists: str(b.MiseEnv) == ""},
		loginFile{path: claudeSettings, mode: "0600", owner: runnerUser, dir: claudeDir, content: settings},
		// Claude Code rewrites this file on every start, so its content cannot be compared.
		loginFile{path: claudeJSON, mode: "0600", owner: runnerUser, dir: homeDir, content: claude, force: str(b.ClaudeJson) != "", keepIfExists: str(b.ClaudeJson) == ""})
	return files, nil
}

// pending lists the files the step has to write: missing, with another mode or owner, or with other content.
func (st *state) pending(ctx context.Context) ([]loginFile, error) {
	files, err := st.loginFiles()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, f := range files {
		if f.content != nil {
			paths = append(paths, f.path)
		}
	}
	states, err := st.h.fileStates(ctx, paths...)
	if err != nil {
		return nil, err
	}
	sums, err := st.h.fileSums(ctx, paths...)
	if err != nil {
		return nil, err
	}
	var out []loginFile
	for _, f := range files {
		if f.content == nil {
			continue
		}
		got, exists := states[f.path]
		switch {
		case !exists, got != strings.TrimPrefix(f.mode, "0")+" "+f.owner+":"+f.owner:
			out = append(out, f)
		case f.keepIfExists:
		case f.force, sums[f.path] != sum(f.content):
			out = append(out, f)
		}
	}
	return out, nil
}

func (st *state) loginsCheck(ctx context.Context) (bool, string, error) {
	pending, err := st.pending(ctx)
	if err != nil {
		return false, err.Error(), nil
	}
	if len(pending) > 0 {
		names := make([]string, len(pending))
		for i, f := range pending {
			names[i] = f.path
		}
		sort.Strings(names)
		return false, "To write: " + strings.Join(names, ", ") + ".", nil
	}
	return true, "The logins are in place (already done). " + usageNote, nil
}

// usageNote is part of the message of the logins step.
const usageNote = "Paid extra usage: the setup hides the command that buys it in Claude Code (DISABLE_EXTRA_USAGE_COMMAND). Codex and Antigravity document no such setting, and the extra usage of a subscription is an account setting at the vendor: turn it off there."

func (st *state) loginsApply(ctx context.Context) error {
	pending, err := st.pending(ctx)
	if err != nil {
		return err
	}
	for _, f := range pending {
		for _, d := range ensureParents(f) {
			if err := st.h.ensureDir(ctx, d, "0700", runnerUser, runnerUser); err != nil {
				return err
			}
		}
		if err := st.h.writeFile(ctx, f.path, f.mode, f.owner, f.owner, f.content); err != nil {
			return err
		}
	}
	return nil
}

// ensureParents lists the directories below the home that a file needs, outermost first.
func ensureParents(f loginFile) []string {
	if f.dir == "" || f.dir == homeDir || f.dir == configDir {
		return nil
	}
	dirs := []string{f.dir}
	if parent := f.dir[:strings.LastIndexByte(f.dir, '/')]; parent != homeDir && strings.HasPrefix(parent, homeDir) {
		dirs = append([]string{parent}, dirs...)
	}
	return dirs
}
