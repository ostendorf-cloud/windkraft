// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// DefaultArguments are the options a start frame may pass to the agent. Each takes one value.
var DefaultArguments = []string{"--effort", "--fallback-model", "--append-system-prompt"}

// reservedArguments are set by the adapter itself and never come from a frame or the configuration.
var reservedArguments = map[string]bool{
	"--model": true, "--permission-mode": true, "--session-id": true, "--resume": true,
	"--dangerously-skip-permissions": true, "--allow-dangerously-skip-permissions": true,
}

var optionName = regexp.MustCompile(`^--[a-z][a-z0-9-]{0,40}$`)

// Policy is what this runner accepts from the server beyond the contract.
type Policy struct {
	// ExtraArguments extend DefaultArguments. Option names only, each takes one value.
	ExtraArguments []string
	// Repositories limits the repositories: entries are "owner" or "owner/repository". Empty allows all.
	Repositories []string
}

// ValidatePolicy checks the entries of a configuration.
func ValidatePolicy(p Policy) error {
	var errs []error
	for _, a := range p.ExtraArguments {
		switch {
		case !optionName.MatchString(a):
			errs = append(errs, fmt.Errorf("allowed agent argument %q is not an option name like --name", a))
		case reservedArguments[a]:
			errs = append(errs, fmt.Errorf("allowed agent argument %q is set by the runner itself", a))
		}
	}
	for _, r := range p.Repositories {
		if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*(/[A-Za-z0-9._-]+)?$`).MatchString(r) {
			errs = append(errs, fmt.Errorf("allowed repository %q is not owner or owner/repository", r))
		}
	}
	return errors.Join(errs...)
}

func (p Policy) argumentAllowed(name string) bool {
	if reservedArguments[name] {
		return false
	}
	for _, a := range DefaultArguments {
		if a == name {
			return true
		}
	}
	for _, a := range p.ExtraArguments {
		if a == name {
			return true
		}
	}
	return false
}

// CheckArguments accepts only allowed options with one value each, as
// "--name value" or "--name=value". Everything else is refused: other options,
// a literal "--", positional words and a value that looks like an option.
func (p Policy) CheckArguments(args []string) error {
	if len(args) > 20 {
		return errors.New("more than 20 arguments")
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 4000 || strings.ContainsRune(a, 0) {
			return errors.New("an argument is too long or holds a NUL byte")
		}
		if name, value, ok := strings.Cut(a, "="); ok && strings.HasPrefix(a, "--") {
			if !p.argumentAllowed(name) {
				return fmt.Errorf("agent argument %s is not on the list of allowed arguments", name)
			}
			if value == "" {
				return fmt.Errorf("agent argument %s has no value", name)
			}
			continue
		}
		if !p.argumentAllowed(a) {
			return fmt.Errorf("agent argument %q is not on the list of allowed arguments", clipText(a, 40))
		}
		if i+1 >= len(args) {
			return fmt.Errorf("agent argument %s has no value", a)
		}
		i++
		if v := args[i]; v == "" || strings.HasPrefix(v, "-") {
			return fmt.Errorf("the value of agent argument %s is empty or starts with a dash", a)
		}
	}
	return nil
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// RepositoryAllowed reports whether the list allows the repository.
func (p Policy) RepositoryAllowed(r Repository) bool {
	if len(p.Repositories) == 0 {
		return true
	}
	for _, entry := range p.Repositories {
		if strings.EqualFold(entry, r.Owner) || strings.EqualFold(entry, r.Slug()) {
			return true
		}
	}
	return false
}
