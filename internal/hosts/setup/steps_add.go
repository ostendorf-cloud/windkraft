// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v4"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

func (st *state) addSteps() []ops.Step {
	return append(ops.CheckSteps(), st.guardStep(true), st.step("agents", st.addProgram, nil))
}

// Keep the drain and restart in one step so every exit restores the previous pause.
func (st *state) addProgram(ctx context.Context) (ok bool, msg string, err error) {
	name := string(*st.body.AddAgent)
	binary := "claude"
	if name != "claude" {
		binary = st.agent(name).Binary
	}
	res, err := st.h.run(ctx, "read the configuration of the runner", "cat "+ops.Quote(configPath))
	if err != nil {
		return false, "", err
	}
	complete, err := st.h.holds(ctx, configPath, []byte(res.Stdout))
	if err != nil {
		return false, "", err
	}
	if !complete {
		return false, "Could not read the complete runner configuration. Check its size and try again.", nil
	}
	data, err := addedConfig(res.Stdout, name, binary)
	if err != nil {
		return false, "", err
	}
	if err = st.drainApply(ctx); err != nil {
		return false, "", err
	}
	defer func() {
		if !st.disabledByDrain {
			return
		}
		cause := err
		if cause == nil {
			cause = errors.New(strings.TrimSuffix(msg, "."))
		}
		// giveUp keeps disabledByDrain when it could not resume the runner.
		if cause = st.giveUp(ctx, cause); st.disabledByDrain {
			ok, msg, err = false, "", cause
		}
	}()
	if err = st.installOne(ctx, name); err != nil {
		return false, "", err
	}
	if data != nil {
		if err = st.h.writeFile(ctx, configPath, "0640", "root", runnerUser, data); err != nil {
			return false, "", err
		}
	}
	before, err := st.s.opt.Registrar.Connection(ctx, st.hostID)
	if err != nil {
		return false, "", err
	}
	if before.RunnerID == uuid.Nil {
		return false, "The host has no linked runner.", nil
	}
	if _, err = st.h.run(ctx, "restart the runner", "systemctl restart windkraft-runner.service"); err != nil {
		return false, "", err
	}
	if err = st.waitForProgram(ctx, before, name); err != nil {
		return false, "", err
	}
	msg = "The runner reported " + name + "."
	if !st.disabledByDrain {
		msg += " It was paused before and stays paused. Resume it on the Runners page so that it takes work."
	}
	return true, msg, nil
}

func (st *state) installOne(ctx context.Context, name string) error {
	if name != "claude" {
		d := st.agent(name)
		links, err := st.linksIntoOpt(ctx)
		if err != nil {
			return err
		}
		if !slices.Contains(links, d.link()) {
			states, err := st.h.fileStates(ctx, d.link())
			if err != nil {
				return err
			}
			if _, exists := states[d.link()]; exists {
				return errors.New("the program link is unmanaged. Check the installation on the host")
			}
		}
		return st.install(ctx, d)
	}
	for _, part := range []struct {
		check checkFn
		apply applyFn
	}{{st.reposCheck, st.reposApply}, {st.packagesCheck, st.packagesApply}} {
		ok, _, err := part.check(ctx)
		if err != nil {
			return err
		}
		if !ok {
			if err := part.apply(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// Edit only the requested YAML key. Marshaling config.File would drop unknown settings.
func addedConfig(raw, name, binary string) ([]byte, error) {
	var file config.File
	var doc yaml.Node
	if yaml.Unmarshal([]byte(raw), &file) != nil || file.Server == "" || file.TokenFile != tokenPath || file.WorkDir == "" || yaml.Unmarshal([]byte(raw), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("repair the runner configuration before adding a program")
	}
	root := doc.Content[0]
	key := name + "_binary"
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value != key {
			continue
		}
		v := root.Content[i+1]
		if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
			return nil, errors.New("invalid program setting")
		}
		if v.Value != "" {
			return nil, nil
		}
		v.SetString(binary)
		return yaml.Marshal(&doc)
	}
	root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: binary})
	return yaml.Marshal(&doc)
}

func (st *state) waitForProgram(ctx context.Context, before ops.RunnerConnection, name string) error {
	ctx, cancel := context.WithTimeout(ctx, st.s.connect.limit)
	defer cancel()
	for {
		c, err := st.s.opt.Registrar.Connection(ctx, st.hostID)
		if err != nil {
			return err
		}
		if c.RunnerID != before.RunnerID {
			return errors.New("the linked runner changed")
		}
		if c.Connected && c.ConnectionID != before.ConnectionID {
			if slices.Contains(c.AgentTypes, name) {
				return nil
			}
			return fmt.Errorf("the runner did not report %s after restart. Check the program path on the host", name)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for a new runner report: %w", ctx.Err())
		case <-time.After(st.s.connect.poll):
		}
	}
}
