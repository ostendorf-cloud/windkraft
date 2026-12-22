// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

// The files of the logins.
const (
	gitconfigPath     = homeDir + "/.gitconfig"
	gitIncludeDir     = homeDir + "/.config/git/windkraft"
	gitUserName       = gitIncludeDir + "/user-name"
	gitUserEmail      = gitIncludeDir + "/user-email"
	gitSigning        = gitIncludeDir + "/signing"
	gitCredential     = gitIncludeDir + "/credential"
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
	// dirs are made before the file, outermost first.
	dirs []string
	// content is what the setup writes.
	content []byte
	// given is true when the form carries the login of this file. A given login overwrites the file.
	given bool
	// force marks a file the setup cannot compare: it is written whenever the form gives it.
	force bool
	// ensureLine is a line the file must hold even when the form gives nothing.
	ensureLine string
	// refreshOnly marks a file that is brought to content only when it is on the host already.
	refreshOnly bool
}

// PublicLine is the line of allowed_signers for a private key.
func PublicLine(email, privateKey string) (string, error) {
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

// gitconfig is ~/.gitconfig of the runner user: only the includes of the parts. Each part is a file
// of its own, so a repeat that gives one login keeps the parts it does not give.
func (st *state) gitconfig() []byte {
	var s strings.Builder
	s.WriteString("# Written by the setup of windkraft. The parts are in " + gitIncludeDir + ".\n[include]\n")
	for _, p := range []string{gitUserName, gitUserEmail, gitSigning, gitCredential} {
		fmt.Fprintf(&s, "\tpath = %s\n", p)
	}
	return []byte(s.String())
}

func (st *state) gitParts() []loginFile {
	b := st.body
	part := func(path, text string) loginFile {
		return loginFile{path: path, mode: "0600", owner: runnerUser, dirs: []string{homeDir + "/.config", homeDir + "/.config/git", gitIncludeDir}, content: []byte(text), given: true}
	}
	var out []loginFile
	if n := str(b.GitName); n != "" {
		out = append(out, part(gitUserName, GitUserName(n)))
	}
	if e := str(b.GitEmail); e != "" {
		out = append(out, part(gitUserEmail, GitUserEmail(e)))
	}
	if str(b.SigningKey) != "" {
		out = append(out, part(gitSigning, GitSigning(signingKeyPath, allowedSigners)))
	}
	if str(b.GhToken) != "" {
		out = append(out, credentialFile())
	}
	return out
}

// credentialFile is the git access to GitHub. It belongs to a GitHub token: the setup writes it
// when the form gives one. A repeat without a token and an update only refresh a file that is there.
func credentialFile() loginFile {
	return loginFile{path: gitCredential, mode: "0600", owner: runnerUser, dirs: []string{homeDir + "/.config", homeDir + "/.config/git", gitIncludeDir}, content: []byte(GitCredential()), given: true}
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
	if plugins := append(st.plugins(), st.listPlugins()...); len(plugins) > 0 {
		markets, _ := m["extraKnownMarketplaces"].(map[string]any)
		if markets == nil {
			markets = map[string]any{}
		}
		enabled, _ := m["enabledPlugins"].(map[string]any)
		if enabled == nil {
			enabled = map[string]any{}
		}
		for _, p := range plugins {
			source := map[string]any{"source": "github", "repo": p.Marketplace}
			if ref := str(p.Ref); ref != "" {
				source["ref"] = ref
			}
			markets[marketplaceName(p.Plugin)] = map[string]any{"source": source}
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

// gitLoginFiles are the files of the git login: the parts, the signing key and the login of gh.
func (st *state) gitLoginFiles() ([]loginFile, error) {
	b := st.body
	files := []loginFile{{path: gitconfigPath, mode: "0600", owner: runnerUser, content: st.gitconfig()}}
	files = append(files, st.gitParts()...)
	// A token that was cleared takes the credential with it: nothing refreshes it then.
	if str(b.GhToken) == "" && !slices.Contains(st.sync.remove, gitCredential) {
		f := credentialFile()
		f.refreshOnly = true
		files = append(files, f)
	}
	if key := str(b.SigningKey); key != "" {
		line, err := PublicLine(str(b.GitEmail), key)
		if err != nil {
			return nil, err
		}
		files = append(files,
			loginFile{path: signingKeyPath, mode: "0600", owner: runnerUser, dirs: []string{homeDir + "/.ssh"}, content: []byte(key + "\n"), given: true},
			loginFile{path: allowedSigners, mode: "0600", owner: runnerUser, dirs: []string{homeDir + "/.config", allowedSignersDir}, content: []byte(line), given: true})
	}
	if t := str(b.GhToken); t != "" {
		files = append(files, loginFile{
			path: ghHosts, mode: "0600", owner: runnerUser, dirs: []string{homeDir + "/.config", ghDir},
			content: GhHosts(t), given: true,
		})
	}
	return files, nil
}

func (st *state) loginFiles() ([]loginFile, error) {
	files, err := st.gitLoginFiles()
	if err != nil || st.sync.gitOnly {
		return files, err
	}
	b := st.body
	files = append(files,
		// The unit of the runner reads both files, so they exist with every choice of programs.
		loginFile{path: claudeEnvPath, mode: "0600", owner: runnerUser, content: keyValueLines(str(b.ClaudeEnv), noExtraUsage), given: str(b.ClaudeEnv) != "", ensureLine: noExtraUsage},
		loginFile{path: miseEnvPath, mode: "0600", owner: runnerUser, content: keyValueLines(str(b.MiseEnv)), given: str(b.MiseEnv) != ""})
	if !claudeChosen(b.Agents) {
		return files, nil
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
		loginFile{path: claudeSettings, mode: "0600", owner: runnerUser, dirs: []string{claudeDir}, content: settings, given: str(b.ClaudeSettings) != ""},
		// Claude Code rewrites this file on every start, so its content cannot be compared.
		loginFile{path: claudeJSON, mode: "0600", owner: runnerUser, content: claude, given: str(b.ClaudeJson) != "", force: str(b.ClaudeJson) != ""})
	return files, nil
}

type actionKind int

const (
	actWrite actionKind = iota
	actFixMode
	actAddLine
)

// loginAction is what the step has to do for one file.
type loginAction struct {
	file loginFile
	kind actionKind
}

// pending lists what the step has to do. A file whose login the form does not give stays as it is:
// the setup writes it only when it is missing, and then only with its own defaults. The check never
// reads a secret: it reads mode and owner, the SHA-256 of a file and whether one line is there.
func (st *state) pending(ctx context.Context) ([]loginAction, error) {
	files, err := st.loginFiles()
	if err != nil {
		return nil, err
	}
	return st.pendingOf(ctx, files)
}

// pendingOf is pending for a list of files.
func (st *state) pendingOf(ctx context.Context, files []loginFile) ([]loginAction, error) {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.path)
	}
	states, err := st.h.fileStates(ctx, paths...)
	if err != nil {
		return nil, err
	}
	sums, err := st.h.fileSums(ctx, paths...)
	if err != nil {
		return nil, err
	}
	var out []loginAction
	for _, f := range files {
		got, exists := states[f.path]
		wantState := strings.TrimPrefix(f.mode, "0") + " " + f.owner + ":" + f.owner
		switch {
		case !exists && f.refreshOnly:
		case !exists, strings.HasPrefix(got, "link "):
			out = append(out, loginAction{f, actWrite})
		case f.given && ((f.force && !st.forced) || sums[f.path] != sum(f.content)):
			out = append(out, loginAction{f, actWrite})
		case f.path == gitconfigPath && sums[f.path] != sum(f.content):
			out = append(out, loginAction{f, actWrite})
		case got != wantState:
			out = append(out, loginAction{f, actFixMode})
		case f.ensureLine != "" && !f.given:
			res, err := st.h.sudo(ctx, "grep -q "+hosts.Quote("^"+strings.SplitN(f.ensureLine, "=", 2)[0]+"=")+" "+hosts.Quote(f.path), nil)
			if err != nil {
				return nil, err
			}
			if res.ExitCode != 0 {
				out = append(out, loginAction{f, actAddLine})
			}
		}
	}
	return out, nil
}

func (st *state) loginsCheck(ctx context.Context) (bool, string, error) {
	pending, err := st.pending(ctx)
	if err != nil {
		return false, err.Error(), nil
	}
	remove, err := st.toRemove(ctx)
	if err != nil {
		return false, "", err
	}
	var open []string
	if len(pending) > 0 {
		names := make([]string, len(pending))
		for i, a := range pending {
			names[i] = a.file.path
		}
		sort.Strings(names)
		open = append(open, "To write: "+strings.Join(names, ", ")+".")
	}
	if len(remove) > 0 {
		open = append(open, "To remove: "+strings.Join(remove, ", ")+".")
	}
	if len(open) > 0 {
		return false, strings.Join(open, " "), nil
	}
	note := "The logins are in place (already done)."
	if !st.sync.gitOnly {
		note += " " + usageNote
	}
	return true, note, nil
}

// usageNote is part of the message of the logins step.
const usageNote = "Paid extra usage: the setup hides the command that buys it in Claude Code (DISABLE_EXTRA_USAGE_COMMAND). Codex and Antigravity document no such setting, and the extra usage of a subscription is an account setting at the vendor: turn it off there."

func (st *state) loginsApply(ctx context.Context) error {
	if st.sync.on {
		// From here on the host holds a login, also when the step stops halfway.
		if err := st.s.opt.Registrar.LoginStarting(ctx, st.hostID); err != nil {
			return err
		}
	}
	if err := st.removeCleared(ctx); err != nil {
		return err
	}
	pending, err := st.pending(ctx)
	if err != nil {
		return err
	}
	// The check that follows the apply must not ask for the files that cannot be compared again.
	st.forced = true
	return st.writeLogins(ctx, pending)
}

// writeLogins does what is pending.
func (st *state) writeLogins(ctx context.Context, pending []loginAction) error {
	for _, a := range pending {
		f := a.file
		switch a.kind {
		case actFixMode:
			if err := st.h.fixMode(ctx, f.path, f.mode); err != nil {
				return err
			}
		case actAddLine:
			// The line is a constant of the setup, not a login. A file that ends without a newline gets one first.
			cmd := fmt.Sprintf(`[ -z "$(tail -c1 %[1]s)" ] || echo >> %[1]s; echo %[2]s >> %[1]s`, hosts.Quote(f.path), hosts.Quote(f.ensureLine))
			if _, err := st.h.run(ctx, "add a line to "+f.path, cmd); err != nil {
				return err
			}
		case actWrite:
			for _, d := range f.dirs {
				if err := st.h.ensureDir(ctx, d, "0700", runnerUser, runnerUser); err != nil {
					return err
				}
			}
			if err := st.h.writeFile(ctx, f.path, f.mode, f.owner, f.owner, f.content); err != nil {
				return err
			}
		}
	}
	return nil
}
