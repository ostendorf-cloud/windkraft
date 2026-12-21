// SPDX-License-Identifier: Elastic-2.0

// Package workflow validates, stores, imports and exports workflows, and
// creates the default workflow at first start.
package workflow

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Keys no step may use, and the targets an outcome may name besides a step.
var (
	reservedKeys   = []string{"next", "done", "canceled", "backlog"}
	specialTargets = []string{"next", "done", "canceled"}
)

// BlockedOutcome is the outcome every agent step accepts without listing it:
// the agent cannot go on and a person must act. No agent step defines it.
const BlockedOutcome = "blocked"

// humanOutcomes are the fixed outcome keys per kind of human step.
var humanOutcomes = map[gen.HumanKind][]string{
	gen.Approval: {"approve", "reject"},
	gen.Answers:  {"answered"},
	gen.Action:   {"done"},
}

var checkOutcomes = []string{"ok", "failed"}

// Limits of the fields of an agent step.
const (
	maxSkills            = 20
	maxInstructionLength = 20000
)

// skillName is the form of the name of a skill.
var skillName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Default values the contract names. They are written into the stored steps.
const (
	defaultAgentTimeout = 3600
	defaultCheckTimeout = 7200
)

// Validate checks the steps of a workflow beyond the schema: unique and not
// reserved keys, outcomes that point at a step or at next, done and canceled,
// outcomes that fit the type of the step, and agent profiles that exist. It
// returns one field error per problem, with the path of the field.
func Validate(steps []gen.Step, profiles map[string]bool) []gen.FieldError {
	return append(ValidateStructure(steps), ValidateProfiles(steps, profiles)...)
}

// ValidateProfiles checks that every agent step names a profile that exists.
func ValidateProfiles(steps []gen.Step, profiles map[string]bool) []gen.FieldError {
	var errs []gen.FieldError
	for i, s := range steps {
		if s.Type != gen.StepTypeAgent || s.Agent == nil {
			continue
		}
		if !profiles[s.Agent.AgentProfile] {
			errs = append(errs, problem.FieldWithDetail(fmt.Sprintf("steps[%d].agent.agent_profile", i), gen.UnknownAgentProfile, s.Agent.AgentProfile))
		}
		if s.Agent.AgentProfiles == nil {
			continue
		}
		for j, name := range *s.Agent.AgentProfiles {
			if !profiles[name] {
				errs = append(errs, problem.FieldWithDetail(fmt.Sprintf("steps[%d].agent.agent_profiles[%d]", i, j), gen.UnknownAgentProfile, name))
			}
		}
	}
	return errs
}

// ValidateStructure checks everything that needs no other table: keys,
// outcomes and the objects of each step type.
func ValidateStructure(steps []gen.Step) []gen.FieldError {
	var errs []gen.FieldError
	add := func(field string, code gen.FieldErrorCode) { errs = append(errs, problem.Field(field, code)) }

	keys := make(map[string]bool, len(steps))
	for i, s := range steps {
		field := fmt.Sprintf("steps[%d].key", i)
		switch {
		case slices.Contains(reservedKeys, s.Key):
			add(field, gen.ReservedKey)
		case keys[s.Key]:
			add(field, gen.NotUnique)
		}
		keys[s.Key] = true
	}

	for i, s := range steps {
		errs = append(errs, validateStep(i, s, keys)...)
	}
	return errs
}

func validateStep(i int, s gen.Step, keys map[string]bool) []gen.FieldError {
	var errs []gen.FieldError
	prefix := fmt.Sprintf("steps[%d]", i)
	add := func(field string, code gen.FieldErrorCode) { errs = append(errs, problem.Field(field, code)) }

	// The sub-object of the type is required, the others are not allowed.
	for _, part := range []struct {
		name    string
		present bool
		want    gen.StepType
	}{
		{"agent", s.Agent != nil, gen.StepTypeAgent},
		{"human", s.Human != nil, gen.StepTypeHuman},
		{"check", s.Check != nil, gen.StepTypeCheck},
	} {
		switch {
		case s.Type == part.want && !part.present:
			add(prefix+"."+part.name, gen.Required)
		case s.Type != part.want && part.present:
			add(prefix+"."+part.name, gen.InvalidFormat)
		}
	}

	if s.Agent != nil && s.Agent.AgentProfiles != nil {
		list := *s.Agent.AgentProfiles
		field := prefix + ".agent.agent_profiles"
		switch {
		case len(list) == 0 || len(list) > maxProfilesPerStep:
			add(field, gen.OutOfRange)
		case list[0] != s.Agent.AgentProfile:
			// The single field is the first preference, so a reader that does not know the list stays right.
			add(field, gen.InvalidFormat)
		case len(slices.Compact(slices.Sorted(slices.Values(list)))) != len(list):
			add(field, gen.NotUnique)
		}
	}

	if s.Type == gen.StepTypeAgent && s.Agent != nil {
		errs = append(errs, validateAgent(prefix+".agent", *s.Agent)...)
	}

	if s.Human != nil && s.Human.SkipWithoutQuestions != nil && *s.Human.SkipWithoutQuestions && s.Human.Kind != gen.Answers {
		add(prefix+".human.skip_without_questions", gen.InvalidFormat)
	}

	seen := map[string]bool{}
	for j, o := range s.Outcomes {
		field := fmt.Sprintf("%s.outcomes[%d]", prefix, j)
		if seen[o.Key] {
			add(field+".key", gen.NotUnique)
		}
		seen[o.Key] = true
		if s.Type == gen.StepTypeAgent && o.Key == BlockedOutcome {
			add(field+".key", gen.ReservedKey)
		}
		if !keys[o.To] && !slices.Contains(specialTargets, o.To) {
			errs = append(errs, problem.FieldWithDetail(field+".to", gen.UnknownStep, o.To))
		}
	}

	if want, fixed := fixedOutcomes(s); fixed {
		if !sameSet(want, outcomeKeys(s.Outcomes)) {
			add(prefix+".outcomes", gen.OutcomesDoNotFit)
		}
	} else if s.Type == gen.StepTypeQueue && len(s.Outcomes) != 1 {
		add(prefix+".outcomes", gen.OutcomesDoNotFit)
	}
	return errs
}

// validateAgent checks the skills, the instruction and the result schema of an
// agent step. A step needs at least one skill or an instruction.
func validateAgent(prefix string, a gen.AgentStep) []gen.FieldError {
	var errs []gen.FieldError
	add := func(field string, code gen.FieldErrorCode) { errs = append(errs, problem.Field(field, code)) }

	skills := 0
	if a.Skills != nil {
		skills = len(*a.Skills)
		if skills > maxSkills {
			add(prefix+".skills", gen.TooLong)
		}
		seen := map[gen.SkillName]bool{}
		for i, name := range *a.Skills {
			field := fmt.Sprintf("%s.skills[%d]", prefix, i)
			switch {
			case !skillName.MatchString(name):
				add(field, gen.InvalidFormat)
			case seen[name]:
				add(field, gen.NotUnique)
			}
			seen[name] = true
		}
	}
	instruction := ""
	if a.Instruction != nil {
		instruction = strings.TrimSpace(*a.Instruction)
		if len(*a.Instruction) > maxInstructionLength {
			add(prefix+".instruction", gen.TooLong)
		}
	}
	if skills == 0 && instruction == "" {
		add(prefix+".skills", gen.Required)
	}
	if a.ResultSchema != nil && !a.ResultSchema.Valid() {
		add(prefix+".result_schema", gen.InvalidFormat)
	}
	return errs
}

// fixedOutcomes returns the outcome keys a human or check step must have.
func fixedOutcomes(s gen.Step) ([]string, bool) {
	switch s.Type {
	case gen.StepTypeHuman:
		if s.Human == nil {
			return nil, false
		}
		want, ok := humanOutcomes[s.Human.Kind]
		return want, ok
	case gen.StepTypeCheck:
		return checkOutcomes, true
	case gen.StepTypeAgent, gen.StepTypeQueue:
	}
	return nil, false
}

func outcomeKeys(outcomes []gen.Outcome) []string {
	keys := make([]string, 0, len(outcomes))
	for _, o := range outcomes {
		keys = append(keys, o.Key)
	}
	return keys
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}

// Normalize writes the defaults of the contract into the steps, so a stored
// workflow reads the same everywhere.
func Normalize(steps []gen.Step) []gen.Step {
	out := slices.Clone(steps)
	for i := range out {
		s := &out[i]
		if s.SkipForUserTasks == nil {
			f := false
			s.SkipForUserTasks = &f
		}
		if s.Agent != nil {
			a := *s.Agent
			if a.TimeoutSeconds == nil {
				t := defaultAgentTimeout
				a.TimeoutSeconds = &t
			}
			if a.Skills == nil {
				none := []gen.SkillName{}
				a.Skills = &none
			}
			if a.ResultSchema == nil {
				schema := gen.Work
				a.ResultSchema = &schema
			}
			if a.ReadOtherRepositories == nil {
				f := false
				a.ReadOtherRepositories = &f
			}
			s.Agent = &a
		}
		if s.Check != nil {
			c := *s.Check
			if c.TimeoutSeconds == nil {
				t := defaultCheckTimeout
				c.TimeoutSeconds = &t
			}
			s.Check = &c
		}
		if s.Human != nil {
			h := *s.Human
			if h.SkipWithoutQuestions == nil {
				f := false
				h.SkipWithoutQuestions = &f
			}
			s.Human = &h
		}
	}
	return out
}

// maxProfilesPerStep is how many profiles one agent step may list.
const maxProfilesPerStep = 3

// Profiles returns the profiles an agent step may run on, in order of
// preference. The old single field is a list of one.
func Profiles(a *gen.AgentStep) []string {
	if a == nil {
		return nil
	}
	if a.AgentProfiles != nil && len(*a.AgentProfiles) > 0 {
		return slices.Clone(*a.AgentProfiles)
	}
	return []string{a.AgentProfile}
}

// ProfileNames lists the agent profile names the steps use.
func ProfileNames(steps []gen.Step) []string {
	var names []string
	for _, s := range steps {
		if s.Type != gen.StepTypeAgent || s.Agent == nil {
			continue
		}
		for _, name := range Profiles(s.Agent) {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// StepKeys lists the keys of the steps in order.
func StepKeys(steps []gen.Step) []string {
	keys := make([]string, 0, len(steps))
	for _, s := range steps {
		keys = append(keys, s.Key)
	}
	return keys
}
