// SPDX-License-Identifier: Elastic-2.0

package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// miseTool is one version of a tool in the data folder of mise.
type miseTool struct {
	// selector is the tool and its version as mise takes them: go@1.27.5.
	selector string
	// path is the folder of the version as install sees it, which may be in a box.
	path string
}

// repairTools looks at the folder of every current tool and installs a tool with
// an empty one again. mise takes an empty folder for an installed tool, so
// `mise install` leaves it alone and a check of the repository finds no program.
func repairTools(ctx context.Context, install checks.Exec, worktree string, result *RepositoryResult) {
	refuse := func(problem string, out checks.Output) {
		result.Problems = append(result.Problems, problem)
		if result.Cause == "" {
			result.Cause = workspace.HostCauseOfText(out.Stderr)
		}
	}
	out, err := install(ctx, "mise", "-C", worktree, "ls", "--current", "--json")
	if err != nil || out.ExitCode != 0 {
		refuse("mise cannot list the tools of the repository"+failure(out, err), out)
		return
	}
	tools, err := currentTools(out.Stdout)
	if err != nil {
		refuse("the tools of the repository cannot be checked: "+err.Error(), checks.Output{})
		return
	}
	for _, tool := range tools {
		if problem, out := repairTool(ctx, install, worktree, tool); problem != "" {
			refuse(problem, out)
			if ctx.Err() != nil {
				return
			}
		}
	}
}

// repairTool returns "" when the folder of a tool holds something, if need be
// after one forced install. out is the output of the forced install that failed.
func repairTool(ctx context.Context, install checks.Exec, worktree string, tool miseTool) (problem string, out checks.Output) {
	empty, problem := emptyTool(ctx, install, tool)
	if problem != "" || !empty {
		return problem, checks.Output{}
	}
	out, err := install(ctx, "mise", "-C", worktree, "install", "--force", "--", tool.selector)
	if err != nil || out.ExitCode != 0 {
		return fmt.Sprintf("the folder of %s was empty and mise install --force failed%s", tool.selector, failure(out, err)), out
	}
	empty, problem = emptyTool(ctx, install, tool)
	if empty {
		problem = fmt.Sprintf("the folder of %s is still empty after mise install --force", tool.selector)
	}
	return problem, checks.Output{}
}

func emptyTool(ctx context.Context, install checks.Exec, tool miseTool) (empty bool, problem string) {
	// The dot at the end follows a link and makes a file an error, not an entry.
	out, err := install(ctx, "ls", "-A", "--", tool.path+"/.")
	if err != nil || out.ExitCode != 0 {
		return false, fmt.Sprintf("the folder of %s cannot be read%s", tool.selector, failure(out, err))
	}
	return out.Stdout == "", ""
}

// currentTools reads the output of `mise ls --current --json`. Its errors hold
// none of the output, which names paths of the host.
func currentTools(list string) ([]miseTool, error) {
	var byName map[string][]struct {
		Version     string `json:"version"`
		InstallPath string `json:"install_path"`
		Installed   bool   `json:"installed"`
	}
	if err := json.Unmarshal([]byte(list), &byName); err != nil || byName == nil {
		return nil, errors.New("mise ls gave no valid list")
	}
	var tools []miseTool
	for name, versions := range byName {
		for _, v := range versions {
			if name == "" || v.Version == "" {
				return nil, errors.New("mise ls gave a tool without a name or a version")
			}
			if v.Version == "system" || strings.HasPrefix(v.Version, "path:") {
				continue // a tool of the host, which mise does not install
			}
			selector := name + "@" + v.Version
			if !v.Installed {
				return nil, fmt.Errorf("%s is not installed after mise install", selector)
			}
			if !filepath.IsAbs(v.InstallPath) {
				return nil, fmt.Errorf("mise ls gave no folder for %s", selector)
			}
			tools = append(tools, miseTool{selector: selector, path: v.InstallPath})
		}
	}
	// A tool of a backend, such as go:example.com/tool, needs the tool it is built
	// with, which has no backend in its name.
	slices.SortFunc(tools, func(a, b miseTool) int {
		backend := func(t miseTool) int { return min(strings.Count(t.selector, ":"), 1) }
		return cmp.Or(cmp.Compare(backend(a), backend(b)), cmp.Compare(a.selector, b.selector), cmp.Compare(a.path, b.path))
	})
	return slices.Compact(tools), nil
}
