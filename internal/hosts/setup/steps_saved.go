// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// savedLimit is how long the runner may look at its tasks: it fetches once for each.
const savedLimit = 20 * time.Minute

// savedCheck holds once savedApply has the proof, or when an earlier removal got past it.
func (st *state) savedCheck(ctx context.Context) (bool, string, error) {
	gone, err := st.userGone(ctx)
	if err != nil {
		return false, "", err
	}
	if gone {
		return true, "The user " + runnerUser + " and its work directory are already gone (already done).", nil
	}
	if st.workSaved {
		return true, "The work of every task on this host is pushed.", nil
	}
	return false, "Nobody looked yet whether the work of the tasks is pushed.", nil
}

// savedApply stops the runner and asks it about every task directory. Unless each one is saved,
// the runner starts again and the removal ends here, before anything is deleted. An earlier removal
// can have stopped after it deleted the service: then only the question is left.
func (st *state) savedApply(ctx context.Context) error {
	exists, active, err := st.runnerService(ctx)
	if err != nil {
		return err
	}
	if exists || active {
		if _, err := st.h.run(ctx, "stop the runner", "systemctl stop windkraft-runner.service"); err != nil {
			return st.startAgain(ctx, err)
		}
	}
	if err := st.proveSaved(ctx); err != nil {
		return st.startAgain(ctx, err)
	}
	st.workSaved = true
	return nil
}

// runnerService reports whether the unit of the runner exists and whether it is anything but
// inactive. A unit without its file can still run. systemctl stop fails for a unit that is neither,
// systemctl start for every unit without its file.
func (st *state) runnerService(ctx context.Context) (exists, active bool, err error) {
	res, err := st.h.run(ctx, "look for the service of the runner", "systemctl show --property LoadState --property ActiveState windkraft-runner.service")
	if err != nil {
		return false, false, err
	}
	f := strings.Fields(res.Stdout)
	return !slices.Contains(f, "LoadState=not-found"), !slices.Contains(f, "ActiveState=inactive"), nil
}

func (st *state) startAgain(ctx context.Context, cause error) error {
	// Also after the operation ran out of time: the host would otherwise stay without its runner.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	// When nobody can tell, the start below says what is wrong.
	if exists, _, err := st.runnerService(ctx); err == nil && !exists {
		return fmt.Errorf("%w. The work directory was not deleted. The runner stays off, because an earlier removal already deleted its service", cause)
	}
	if _, err := st.h.run(ctx, "start the runner again", "systemctl start windkraft-runner.service"); err != nil {
		return fmt.Errorf("%w. Nothing was deleted, but the runner did not start again: %w", cause, err)
	}
	return fmt.Errorf("%w. Nothing was deleted and the runner runs again", cause)
}

func (st *state) proveSaved(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, savedLimit+time.Minute)
	defer cancel()
	res, err := st.h.sudo(cctx, serviceCommand(savedLimit, "work-saved", "--config", configPath), nil)
	if err != nil {
		return fmt.Errorf("look whether the work is pushed: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("the runner could not tell whether the work is pushed (exit %d): %s", res.ExitCode, st.h.output(res))
	}
	var open []workspace.TaskWork
	for line := range strings.Lines(res.Stdout) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		var t workspace.TaskWork
		if err := json.Unmarshal([]byte(line), &t); err != nil || t.Task == "" {
			return fmt.Errorf("the runner gave an answer about the work that cannot be read: %s", clip(st.h.hide(line), smokeProblemRunes))
		}
		if t.State != workspace.WorkSaved {
			open = append(open, t)
		}
	}
	if len(open) == 0 {
		return nil
	}
	return st.unsavedError(ctx, open)
}

// unsavedError names every task whose work is not proved to be pushed.
func (st *state) unsavedError(ctx context.Context, open []workspace.TaskWork) error {
	var ids []uuid.UUID
	for _, t := range open {
		if id, err := uuid.Parse(t.Task); err == nil {
			ids = append(ids, id)
		}
	}
	// Without the numbers the directories name the tasks.
	numbers, _ := st.s.opt.Registrar.TaskNumbers(ctx, ids)
	var unsaved, unknown []string
	for _, t := range open {
		name := "tasks/" + clip(strconv.Quote(t.Task), smokeLineRunes)
		if id, err := uuid.Parse(t.Task); err == nil {
			name = "tasks/" + id.String()
			if n, ok := numbers[id]; ok {
				name = "#" + strconv.FormatInt(n, 10)
			}
		}
		if t.State == workspace.WorkUnsaved {
			unsaved = append(unsaved, name)
			continue
		}
		if t.Reason != "" {
			name += " (" + clip(st.h.hide(t.Reason), smokeProblemRunes) + ")"
		}
		unknown = append(unknown, name)
	}
	var parts []string
	for _, p := range []struct {
		text string
		list []string
	}{{"work that is not pushed: ", unsaved}, {"work that could not be checked: ", unknown}} {
		if len(p.list) > 0 {
			slices.Sort(p.list)
			parts = append(parts, p.text+strings.Join(p.list, ", "))
		}
	}
	return fmt.Errorf("this host holds %s", strings.Join(parts, ", and "))
}
