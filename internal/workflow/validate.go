// SPDX-License-Identifier: Elastic-2.0

// Package workflow validates, stores, imports and exports workflows, and
// brings the built-in ones to the release at every start.
package workflow

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
)

// Keys no step may use, and the targets an outcome may name besides a step.
var (
	reservedKeys   = []string{"next", "done", "canceled", "backlog"}
	specialTargets = []string{"next", "done", "canceled"}
)

// BlockedOutcome is the outcome every agent step accepts without listing it:
// the agent cannot go on and a person must act. No agent step defines it.
const BlockedOutcome = "blocked"

// DuplicateOutcome is the outcome key that closes a task as a duplicate, when
// it leads to canceled. Its result then names the original in duplicate_of.
const DuplicateOutcome = "duplicate"

// ApproveOutcome is the outcome key that approves on an Approval step.
const ApproveOutcome = "approve"

// humanOutcomes are the fixed outcome keys per kind of human step.
var humanOutcomes = map[gen.HumanKind][]string{
	gen.Approval: {ApproveOutcome, "reject"},
	gen.Answers:  {"answered"},
	gen.Action:   {"done"},
}

var checkOutcomes = []string{"ok", "failed"}

// maxInstructionLength is the limit of the instruction of an agent step.
const maxInstructionLength = 20000

// MaxFallbacks is how many fallbacks one choice may have.
const MaxFallbacks = 3

// modelName is the form of the name of a model, as the contract says.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,79}$`)

// accountName is the form of the name of a provider account.
var accountName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,59}$`)

// Default values the contract names. They are written into the stored steps.
const (
	defaultAgentTimeout = 3600
	defaultCheckTimeout = 7200
)

// Validate checks the steps of a workflow beyond the schema: unique and not
// reserved keys, outcomes that point at a step or at next, done and canceled,
// outcomes that fit the type of the step, and choices that name an account that
// exists and fits the provider. Steps that are sound in themselves must not lead
// in a circle in which none waits. accounts maps the name of each account to its
// family. It returns one field error per problem, with the path of the field.
func Validate(steps []gen.Step, accounts map[string]string) []gen.FieldError {
	errs := ValidateStructure(steps)
	if len(errs) == 0 {
		// The circle check needs outcomes that exist and fit. It is not part of
		// ValidateStructure: a stored workflow with a circle stays readable.
		errs = validateCircles(steps)
	}
	return append(errs, ValidateAccounts(steps, accounts)...)
}

// ValidateAccounts checks that every account a choice of an agent step names
// exists and has a family the provider of the choice fits.
func ValidateAccounts(steps []gen.Step, accounts map[string]string) []gen.FieldError {
	var errs []gen.FieldError
	for i, s := range steps {
		if s.Type != gen.StepTypeAgent || s.Agent == nil {
			continue
		}
		prefix := fmt.Sprintf("steps[%d].agent", i)
		if s.Agent.Run != nil {
			errs = append(errs, ValidateChoiceAccount(prefix+".run", *s.Agent.Run, accounts)...)
		}
		if s.Agent.Fallbacks != nil {
			for j, c := range *s.Agent.Fallbacks {
				errs = append(errs, ValidateChoiceAccount(fmt.Sprintf("%s.fallbacks[%d]", prefix, j), c, accounts)...)
			}
		}
	}
	return errs
}

// ValidateChoiceAccount checks the account of a choice, if it names one: it
// exists and its family fits the provider of the choice.
func ValidateChoiceAccount(field string, c gen.RunChoice, accounts map[string]string) []gen.FieldError {
	if c.Account == nil {
		return nil
	}
	family, ok := accounts[*c.Account]
	switch {
	case !ok:
		return []gen.FieldError{problem.FieldWithDetail(field+".account", gen.UnknownProviderAccount, *c.Account)}
	case !provider.Fits(string(c.Provider), family):
		return []gen.FieldError{problem.FieldWithDetail(field+".account", gen.ProviderAccountMismatch,
			fmt.Sprintf("The account %s is of the family %s, which %s cannot sign in with.", *c.Account, family, c.Provider))}
	}
	return nil
}

// ValidateChoice checks what needs no table: the provider and the model.
func ValidateChoice(field string, c gen.RunChoice) []gen.FieldError {
	var errs []gen.FieldError
	if !slices.Contains([]gen.AgentType{gen.Claude, gen.Codex, gen.Antigravity, gen.Opencode}, c.Provider) {
		errs = append(errs, problem.Field(field+".provider", gen.InvalidFormat))
	}
	if c.Model != nil && !modelName.MatchString(*c.Model) {
		errs = append(errs, problem.Field(field+".model", gen.InvalidModel))
	}
	if c.Account != nil && !accountName.MatchString(*c.Account) {
		errs = append(errs, problem.Field(field+".account", gen.InvalidFormat))
	}
	if c.Thinking != nil {
		model := ""
		if c.Model != nil {
			model = *c.Model
		}
		if !slices.Contains(provider.ThinkingLevels(string(c.Provider), model), string(*c.Thinking)) {
			errs = append(errs, problem.Field(field+".thinking", gen.InvalidThinking))
		}
	}
	return errs
}

// AccountNames lists the names of the accounts the choices of the steps use.
func AccountNames(steps []gen.Step) []string {
	var names []string
	add := func(c gen.RunChoice) {
		if c.Account != nil && !slices.Contains(names, *c.Account) {
			names = append(names, *c.Account)
		}
	}
	for _, s := range steps {
		if s.Type != gen.StepTypeAgent || s.Agent == nil {
			continue
		}
		if s.Agent.Run != nil {
			add(*s.Agent.Run)
		}
		if s.Agent.Fallbacks != nil {
			for _, c := range *s.Agent.Fallbacks {
				add(c)
			}
		}
	}
	return names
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
		if s.Agent != nil && s.Agent.RunnerPublication != nil && *s.Agent.RunnerPublication {
			errs = append(errs, validatePublication(steps, i)...)
		}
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

	if s.Type == gen.StepTypeAgent && s.Agent != nil {
		errs = append(errs, validateAgent(prefix+".agent", *s.Agent)...)
	}

	if s.Human != nil && s.Human.SkipWithoutQuestions != nil && *s.Human.SkipWithoutQuestions && s.Human.Kind != gen.Answers {
		add(prefix+".human.skip_without_questions", gen.InvalidFormat)
	}

	if h := s.Human; h != nil && h.PersonOnly != nil && *h.PersonOnly {
		// A task of a person would pass a step it skips, so it would never be approved.
		if h.Kind != gen.Approval || (s.SkipForUserTasks != nil && *s.SkipForUserTasks) {
			add(prefix+".human.person_only", gen.InvalidFormat)
		}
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

// validateAgent checks what runs an agent step, its instruction and its result
// schema.
func validateAgent(prefix string, a gen.AgentStep) []gen.FieldError {
	var errs []gen.FieldError
	add := func(field string, code gen.FieldErrorCode) { errs = append(errs, problem.Field(field, code)) }

	if a.Run != nil {
		errs = append(errs, ValidateChoice(prefix+".run", *a.Run)...)
	}
	if a.Fallbacks != nil {
		if len(*a.Fallbacks) > MaxFallbacks {
			add(prefix+".fallbacks", gen.OutOfRange)
		}
		for i, c := range *a.Fallbacks {
			errs = append(errs, ValidateChoice(fmt.Sprintf("%s.fallbacks[%d]", prefix, i), c)...)
		}
	}

	switch {
	case strings.TrimSpace(a.Instruction) == "":
		add(prefix+".instruction", gen.Required)
	case len(a.Instruction) > maxInstructionLength:
		add(prefix+".instruction", gen.TooLong)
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
			if a.ResultSchema == nil {
				schema := gen.Work
				a.ResultSchema = &schema
			}
			if a.ReadOtherRepositories == nil {
				f := false
				a.ReadOtherRepositories = &f
			}
			if a.Push == nil {
				t := true
				a.Push = &t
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
			if h.PersonOnly == nil {
				f := false
				h.PersonOnly = &f
			}
			s.Human = &h
		}
	}
	return out
}

// PersonOnly reports whether only a signed-in person answers the step.
func PersonOnly(s gen.Step) bool {
	return s.Human != nil && s.Human.PersonOnly != nil && *s.Human.PersonOnly
}

// StepKeys lists the keys of the steps in order.
func StepKeys(steps []gen.Step) []string {
	keys := make([]string, 0, len(steps))
	for _, s := range steps {
		keys = append(keys, s.Key)
	}
	return keys
}

func validatePublication(steps []gen.Step, index int) []gen.FieldError {
	var errs []gen.FieldError
	add := func(detail string) {
		errs = append(errs, problem.FieldWithDetail(fmt.Sprintf("steps[%d].agent.runner_publication", index), gen.InvalidFormat, detail))
	}
	if steps[index].Key != "open_pr" || steps[index].Type != gen.StepTypeAgent {
		add("Enable runner publication only on the open_pr agent step.")
		return errs
	}
	for _, req := range []struct{ key, success, target, back string }{
		{"implement", "implemented", "review", ""},
		{"review", "approved", "security", "changes_requested"},
		{"security", "approved", "open_pr", "changes_requested"},
		{"open_pr", "opened", "", "needs_work"},
	} {
		i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == req.key })
		if i < 0 || steps[i].Type != gen.StepTypeAgent || steps[i].Agent == nil {
			add("Add the " + req.key + " agent step.")
			continue
		}
		step := steps[i]
		if step.SkipForUserTasks != nil && *step.SkipForUserTasks {
			add("Run " + step.Key + " for personal tasks too.")
		}
		if req.back == "changes_requested" && (step.Agent.Independent == nil || !*step.Agent.Independent) {
			add("Mark " + req.key + " as independent.")
		}
		check := func(key, target string) {
			for _, o := range step.Outcomes {
				if o.Key != key {
					continue
				}
				to := o.To
				if to == "next" && i+1 < len(steps) {
					to = steps[i+1].Key
				}
				if target != "" && to != target {
					add("Route " + step.Key + "." + key + " to " + target + ".")
				}
				return
			}
			add("Add the " + key + " outcome to " + step.Key + ".")
		}
		check(req.success, req.target)
		if req.back != "" {
			check(req.back, "implement")
		}
	}
	return errs
}
