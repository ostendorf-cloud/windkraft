// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"regexp"
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// FeatureAccounts is the feature of the hello of a runner that can use further accounts of one
// program, each with a login directory of its own. A server sends no frame with a login to a
// runner without it: such a runner would use the default login.
const FeatureAccounts = "accounts"

// MaxAccounts is how many accounts a runner holds at most.
const MaxAccounts = 100

// loginPattern is the form of the name of an account.
var loginPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// ValidLogin tells whether a text may name a login directory: the name of an account, which is
// never a path. The empty text is the default login and is not a name.
func ValidLogin(login string) bool { return len(login) <= 60 && loginPattern.MatchString(login) }

// AccountRef names one further account of a runner.
type AccountRef struct {
	AgentType gen.AgentType `json:"agent_type"`
	Login     string        `json:"login"`
}

// Accounts tells the runner which further accounts it has. The server sends it after the
// welcome and after each change.
type Accounts struct {
	Type     string       `json:"type"`
	Accounts []AccountRef `json:"accounts"`
}

// Valid returns the entries that name an agent type and a login, each once.
func (a *Accounts) Valid() []AccountRef {
	var out []AccountRef
	for _, r := range a.Accounts {
		if len(out) >= MaxAccounts {
			break
		}
		if r.AgentType.Valid() && ValidLogin(r.Login) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// AccountLimits are the limits of one further account, as its program reported them.
type AccountLimits struct {
	Login     string        `json:"login"`
	AgentType gen.AgentType `json:"agent_type"`
	Limits    []Limit       `json:"limits"`
}
