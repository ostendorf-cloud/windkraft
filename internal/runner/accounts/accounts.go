// SPDX-License-Identifier: Elastic-2.0

// Package accounts holds the login directories of the further accounts of an
// agent program on a host. The default login of a program stays where the
// program keeps it. Every other account has a directory of its own, which the
// program takes from CLAUDE_CONFIG_DIR or CODEX_HOME.
package accounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Dir is the directory in the home of the runner user that holds the login
// directories.
const Dir = ".windkraft-accounts"

// layout is what one program keeps in its default directory that every account
// shares, and where that directory is.
type layout struct {
	// dir is the folder of the program below Dir.
	dir    string
	home   string
	shared []string
}

var layouts = map[gen.AgentType]layout{
	gen.Claude: {dir: "claude", home: ".claude", shared: []string{"plugins", "settings.json", "CLAUDE.md", "skills", "agents", "commands"}},
	gen.Codex:  {dir: "codex", home: ".codex", shared: []string{"plugins", ".tmp/marketplaces", "config.toml", "AGENTS.md", "skills", "prompts"}},
}

// Supported tells whether a program can use a login directory of its own.
func Supported(agentType gen.AgentType) bool {
	_, ok := layouts[agentType]
	return ok
}

// Path is the login directory of an account.
func Path(home string, agentType gen.AgentType, login string) (string, error) {
	l, ok := layouts[agentType]
	if !ok {
		return "", fmt.Errorf("%s keeps one login for each user: it has no further accounts", agentType)
	}
	if !wire.ValidLogin(login) {
		return "", fmt.Errorf("%q is not an account name", login)
	}
	// Both parts of the path are one plain folder: the program's comes from the table, and a valid
	// name is what cleaning it below a root leaves. CodeQL follows this, not the pattern of another
	// package.
	name := filepath.Clean("/" + login)[1:]
	return filepath.Join(home, Dir, l.dir, name), nil
}

// mu serializes Prepare: two runs of one account may start at the same time.
var mu sync.Mutex

// Prepare makes the login directory of an account ready and returns it. The
// directory is readable by the runner user alone. It links what the accounts
// share with the default directory of the program, and for Claude Code marks
// the onboarding as done and the work directory as trusted, so no dialog stops
// a run. A warning names something of the host that was left as it is.
func Prepare(home string, agentType gen.AgentType, login, workDir string) (dir string, warnings []string, err error) {
	return prepare(home, agentType, login, workDir, false)
}

// PrepareCodexPlugins repairs only the shared plugin directory during Update.
// PluginView reads the account's existing settings and marketplace links.
func PrepareCodexPlugins(home, login string) error {
	_, _, err := prepare(home, gen.Codex, login, "", true)
	return err
}

func prepare(home string, agentType gen.AgentType, login, workDir string, pluginsOnly bool) (dir string, warnings []string, err error) {
	dir, err = Path(home, agentType, login)
	if err != nil {
		return "", nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	paths := privatePaths(home, dir, agentType)
	if pluginsOnly {
		paths = accountPaths(home, dir)
	}
	for _, d := range paths {
		if err := privateDir(d); err != nil {
			return "", nil, err
		}
	}
	l := layouts[agentType]
	if agentType == gen.Codex {
		unlock, err := lockAccount(dir)
		if err != nil {
			return "", nil, fmt.Errorf("lock Codex account: %w", err)
		}
		defer unlock()
	}
	for _, name := range l.shared {
		if pluginsOnly && name != "plugins" {
			continue
		}
		target, local := filepath.Join(home, l.home, name), filepath.Join(dir, name)
		if agentType == gen.Codex && name == "plugins" {
			if handled, err := shareEmpty(target, local); err != nil || handled {
				if err != nil {
					return "", nil, err
				}
				continue
			}
		}
		warning, err := link(target, local)
		if err != nil {
			return "", nil, err
		}
		if warning != "" {
			warnings = append(warnings, warning)
		}
	}
	if agentType == gen.Claude {
		warning, err := trust(filepath.Join(dir, ".claude.json"), workDir)
		if err != nil {
			return "", nil, err
		}
		if warning != "" {
			warnings = append(warnings, warning)
		}
	}
	return dir, warnings, nil
}

func accountPaths(home, dir string) []string {
	return []string{filepath.Join(home, Dir), filepath.Dir(dir), dir}
}

func privatePaths(home, dir string, program gen.AgentType) []string {
	paths := accountPaths(home, dir)
	if program == gen.Codex {
		paths = append(paths, filepath.Join(dir, ".tmp"))
	}
	return paths
}

// privateDir makes a directory of mode 0700. A link or a file in its place is
// refused, so a login never lands outside the home of the runner user.
func privateDir(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("make the login directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("make the login directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory: remove it", path)
	}
	if err := os.Chmod(path, 0o700); err != nil { //nolint:gosec // A directory needs the execute bit.
		return fmt.Errorf("protect the login directory: %w", err)
	}
	return nil
}

// link points name at target when target exists. A file or directory that is
// already at name stays.
func link(target, name string) (warning string, err error) {
	if _, err := os.Stat(target); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("look for %s: %w", target, err)
	}
	info, err := os.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", fmt.Errorf("look for %s: %w", name, err)
	case info.Mode()&fs.ModeSymlink == 0:
		return fmt.Sprintf("%s is not a link to %s: the account uses its own", name, target), nil
	default:
		if have, err := os.Readlink(name); err == nil && have == target {
			return "", nil
		}
		if err := os.Remove(name); err != nil {
			return "", fmt.Errorf("replace the link %s: %w", name, err)
		}
	}
	if err := os.Symlink(target, name); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("link %s: %w", name, err)
	}
	return "", nil
}

// trust adds to the file of Claude Code what the host setup writes into the one
// of the default login: the onboarding is done and the work directory trusted.
// The file is written only when one of the two is missing.
func trust(path, workDir string) (warning string, err error) {
	doc := map[string]any{}
	data, err := os.ReadFile(path) //nolint:gosec // A fixed name in the login directory.
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", fmt.Errorf("read %s: %w", path, err)
	default:
		if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
			return path + " is not a JSON object: it stays as it is", nil
		}
	}
	changed := false
	if done, _ := doc["hasCompletedOnboarding"].(bool); !done {
		doc["hasCompletedOnboarding"], changed = true, true
	}
	if workDir != "" {
		projects, _ := doc["projects"].(map[string]any)
		if projects == nil {
			projects = map[string]any{}
		}
		project, _ := projects[workDir].(map[string]any)
		if project == nil {
			project = map[string]any{}
		}
		if ok, _ := project["hasTrustDialogAccepted"].(bool); !ok {
			project["hasTrustDialogAccepted"], changed = true, true
			projects[workDir], doc["projects"] = project, projects
		}
	}
	if !changed {
		return "", nil
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode %s: %w", path, err)
	}
	tmp := path + ".windkraft"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o600); err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	return "", nil
}

// A marketplace name or a remote receipt alone cannot establish that Codex
// installed the contents automatically. Rmdir also refuses a concurrent addition.
func shareEmpty(target, local string) (bool, error) {
	info, err := os.Lstat(local)
	if err != nil || !info.IsDir() {
		return false, nil
	}
	shared, err := os.Stat(target)
	if err != nil || !shared.IsDir() {
		return false, nil
	}
	entries, err := os.ReadDir(local)
	if err != nil || len(entries) != 0 {
		return false, nil
	}
	return replaceEmpty(target, local, os.Symlink)
}

func replaceEmpty(target, local string, symlink func(string, string) error) (bool, error) {
	stage, err := os.MkdirTemp(filepath.Dir(local), ".plugins-")
	if err != nil {
		return false, fmt.Errorf("stage %s: %w", local, err)
	}
	defer func() { _ = os.Remove(stage) }()
	saved := filepath.Join(stage, "original")
	if err := os.Rename(local, saved); err != nil {
		return false, fmt.Errorf("save %s: %w", local, err)
	}
	restore := func(cause error) (bool, error) {
		if err := os.Rename(saved, local); err != nil {
			return false, fmt.Errorf("restore %s from %s: %w", local, saved, errors.Join(cause, err))
		}
		return false, cause
	}
	if err := symlink(target, local); err != nil {
		return restore(fmt.Errorf("link %s: %w", local, err))
	}
	if err := syscall.Rmdir(saved); err != nil {
		link, inspectErr := os.Lstat(local)
		if inspectErr != nil || link.Mode()&os.ModeSymlink == 0 {
			return false, fmt.Errorf("link changed, original at %s: %w", saved, err)
		}
		if removeErr := removeSharedLink(local, stage, target, link); removeErr != nil {
			return false, fmt.Errorf("restore from %s: %w", saved, removeErr)
		}
		return restore(nil)
	}
	return true, nil
}

// Move the entry into private staging before unlinking it. A writer can
// replace the inspected link while the account directory is still live.
func removeSharedLink(local, stage, target string, link fs.FileInfo) error {
	candidate := filepath.Join(stage, "candidate")
	if err := os.Rename(local, candidate); err != nil {
		return fmt.Errorf("stage link: %w", err)
	}
	info, err := os.Lstat(candidate)
	if err == nil && os.SameFile(info, link) {
		if dest, err := os.Readlink(candidate); err == nil && dest == target {
			return os.Remove(candidate)
		}
	}
	// Link refuses to overwrite a newer entry at the account path.
	if err := os.Link(candidate, local); err != nil {
		return fmt.Errorf("replacement saved at %s: %w", candidate, err)
	}
	if err := os.Remove(candidate); err != nil {
		return fmt.Errorf("remove extra link at %s: %w", candidate, err)
	}
	return fmt.Errorf("link changed at %s", local)
}

// PluginView projects the links Prepare would create into a disposable home.
// Existing account files take precedence, even before the first run.
func PluginView(home string, program gen.AgentType, login, view string) ([]string, error) {
	dir, err := Path(home, program, login)
	if err != nil {
		return nil, err
	}
	for _, path := range privatePaths(home, dir, program) {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", path, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a directory", path)
		}
	}
	l := layouts[program]
	var warnings []string
	for _, name := range l.shared {
		local := filepath.Join(dir, name)
		source := local
		info, err := os.Lstat(local)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			source = filepath.Join(home, l.home, name)
			if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return warnings, fmt.Errorf("inspect %s: %w", source, err)
			}
		case err != nil:
			return warnings, fmt.Errorf("inspect %s: %w", local, err)
		case name == "plugins" && info.Mode()&fs.ModeSymlink == 0:
			warnings = append(warnings, local+" is a private plugin folder. Windkraft left it in place.")
		}
		dst := filepath.Join(view, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return warnings, fmt.Errorf("prepare plugin view: %w", err)
		}
		if err := os.Symlink(source, dst); err != nil {
			return warnings, fmt.Errorf("show %s: %w", local, err)
		}
	}
	return warnings, nil
}
