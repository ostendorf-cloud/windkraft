// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// MaxSlots is the most slots the API accepts for one agent type.
const MaxSlots = 50

// MinPriority and MaxPriority bound the runner priority the API accepts.
const (
	MinPriority = -100
	MaxPriority = 100
)

// CheckPriority checks a runner priority before it is sent.
func CheckPriority(n int) error {
	if n < MinPriority || n > MaxPriority {
		return fmt.Errorf("the runner priority is %d: use a whole number from %d to %d", n, MinPriority, MaxPriority)
	}
	return nil
}

// RunnerMetricsRanges are the ranges the API serves, in the order of their length.
var RunnerMetricsRanges = []string{"1h", "24h", "7d", "30d", "365d"}

// GetRunner returns one runner by its ID.
func (c *Client) GetRunner(ctx context.Context, id uuid.UUID) (gen.Runner, error) {
	var out gen.Runner
	err := c.do(ctx, http.MethodGet, "/runners/"+id.String(), nil, nil, &out)
	return out, err
}

// ReplaceRunner writes the whole runner. A field the body leaves out is reset, so
// change a runner with ChangeRunner.
func (c *Client) ReplaceRunner(ctx context.Context, id uuid.UUID, in gen.RunnerWrite) (gen.Runner, error) {
	var out gen.Runner
	err := c.do(ctx, http.MethodPut, "/runners/"+id.String(), nil, in, &out)
	return out, err
}

// RunnerWrite copies the fields of a read runner that a write takes: the name, whether it is
// enabled, whether its runs read, its runner priority, and every capacity with its slots. A capacity names its account
// only when its agent type has several, so that the server knows which one is meant. The hours are
// left out, so the server keeps them.
func RunnerWrite(r gen.Runner) gen.RunnerWrite {
	w := gen.RunnerWrite{
		Name:       r.Name,
		Enabled:    r.Enabled,
		ReadAccess: r.ReadAccess,
		Priority:   &r.Priority,
		Capacity:   make([]gen.RunnerCapacity, 0, len(r.Capacity)),
	}
	count := map[gen.AgentType]int{}
	for _, c := range r.Capacity {
		count[c.AgentType]++
	}
	for _, c := range r.Capacity {
		// A capacity that stays keeps its account on the server: the account of an agent type is set with
		// `providers attach`.
		entry := gen.RunnerCapacity{AgentType: c.AgentType, Slots: c.Slots}
		if count[c.AgentType] > 1 {
			entry.Account = c.Account
		}
		w.Capacity = append(w.Capacity, entry)
	}
	return w
}

// ChangeRunner reads a runner, lets change edit what the API takes, and writes the whole object
// back. The API has no change of single fields, so a change made in the web app between the read
// and the write is lost.
func (c *Client) ChangeRunner(ctx context.Context, ref string, change func(*gen.RunnerWrite) error) (gen.Runner, error) {
	r, err := c.FindRunnerRecord(ctx, ref)
	if err != nil {
		return gen.Runner{}, err
	}
	// The list may be a little older than the runner: read it again before the write.
	if r, err = c.GetRunner(ctx, r.Id); err != nil {
		return gen.Runner{}, err
	}
	w := RunnerWrite(r)
	if err := change(&w); err != nil {
		return gen.Runner{}, err
	}
	return c.ReplaceRunner(ctx, r.Id, w)
}

// RunnerMetrics returns the samples of a runner for a range such as 24h.
func (c *Client) RunnerMetrics(ctx context.Context, id uuid.UUID, rng string) (gen.RunnerMetricsSeries, error) {
	var out gen.RunnerMetricsSeries
	err := c.do(ctx, http.MethodGet, "/runners/"+id.String()+"/metrics", url.Values{"range": {rng}}, nil, &out)
	return out, err
}

// CheckRunnerSignIn asks a connected runner to read the sign-in state of its programs again. The
// answer is 202: the state arrives later and is part of the runner.
func (c *Client) CheckRunnerSignIn(ctx context.Context, id uuid.UUID) error {
	return c.do(ctx, http.MethodPost, "/runners/"+id.String()+"/sign-in-check", nil, nil, nil)
}

// CreateRunner creates a runner. The token in the answer is shown once.
func (c *Client) CreateRunner(ctx context.Context, in gen.RunnerWrite) (gen.RunnerWithToken, error) {
	var out gen.RunnerWithToken
	err := c.do(ctx, http.MethodPost, "/runners", nil, in, &out)
	return out, err
}

// RotateRunnerToken makes a new token for a runner. The old one stops working at once.
func (c *Client) RotateRunnerToken(ctx context.Context, id uuid.UUID) (gen.RunnerWithToken, error) {
	var out gen.RunnerWithToken
	err := c.do(ctx, http.MethodPost, "/runners/"+id.String()+"/rotate-token", nil, nil, &out)
	return out, err
}

// TokenFile is a file that is made before a token exists and takes the token after.
type TokenFile struct {
	f    *os.File
	path string
}

// OpenTokenFile makes the file for a token. It refuses an empty path and a file that exists, and it
// makes no folder, so a mistake shows before the request that mints a token.
func OpenTokenFile(path string) (*TokenFile, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("the token file is empty")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // The person names the path.
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("the token file %s exists: name a file that does not exist", path)
		}
		return nil, fmt.Errorf("make the token file: %w", err)
	}
	return &TokenFile{f: f, path: path}, nil
}

// Path is the path of the file.
func (t *TokenFile) Path() string { return t.path }

// Discard removes the file, when the request failed and no token exists.
func (t *TokenFile) Discard() {
	_ = t.f.Close()
	_ = os.Remove(t.path)
}

// Write stores the token and a newline, flushes it and closes the file. The error never holds the
// token.
func (t *TokenFile) Write(token string) error {
	_, err := t.f.WriteString(token + "\n")
	if err == nil {
		err = t.f.Sync()
	}
	if cerr := t.f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("the server made the token, but writing %s failed (%w): the token is lost, run `windkraft runners rotate-token` to make a new one", t.path, err)
	}
	return nil
}

// maxRunningSessions is the most running sessions the client reads to count the slots in use.
const maxRunningSessions = 1000

// SlotSetting is the number of slots of one agent type, or of one of its accounts.
type SlotSetting struct {
	AgentType gen.AgentType
	// Account is empty for the only account of the agent type.
	Account string
	Slots   int
}

// ParseSlots reads settings such as claude=2 and codex:work-2=1. A value may hold a comma list. An
// unknown agent type, a number outside 0 to 50 and the same type or account twice are errors. So is a
// type that is named both with and without an account.
func ParseSlots(values []string) ([]SlotSetting, error) {
	var out []SlotSetting
	seen := map[gen.AgentType]map[string]bool{}
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, n, ok := strings.Cut(part, "=")
			if !ok {
				return nil, fmt.Errorf("the slots %q are not <agent type>=<number>, for example claude=2", part)
			}
			name, account, hasAccount := strings.Cut(name, ":")
			account = strings.TrimSpace(account)
			t := gen.AgentType(strings.TrimSpace(name))
			if !t.Valid() {
				return nil, fmt.Errorf("the agent type %q is unknown: use %s", t, agentTypeList())
			}
			slots, err := strconv.Atoi(strings.TrimSpace(n))
			if err != nil || slots < 0 || slots > MaxSlots {
				return nil, fmt.Errorf("the slots of %s are %q: use a whole number from 0 to %d", t, n, MaxSlots)
			}
			if hasAccount && account == "" {
				return nil, fmt.Errorf("the slots %q name no account: write %s=<number> or %s:<account>=<number>", part, t, t)
			}
			if seen[t] == nil {
				seen[t] = map[string]bool{}
			}
			switch {
			case seen[t][account] && account == "":
				return nil, fmt.Errorf("the agent type %s is named twice", t)
			case seen[t][account]:
				return nil, fmt.Errorf("the account %s of %s is named twice", account, t)
			case len(seen[t]) > 0 && (account == "" || seen[t][""]):
				return nil, fmt.Errorf("the agent type %s is named with and without an account", t)
			}
			seen[t][account] = true
			out = append(out, SlotSetting{AgentType: t, Account: account, Slots: slots})
		}
	}
	return out, nil
}

// AgentTypes are the agent programs a runner can run.
var AgentTypes = []gen.AgentType{gen.Antigravity, gen.Claude, gen.Codex, gen.Opencode}

func agentTypeList() string {
	names := make([]string, len(AgentTypes))
	for i, t := range AgentTypes {
		names[i] = string(t)
	}
	return strings.Join(names, ", ")
}

// ApplySlots sets the slots of the named agent types and accounts. A capacity the runner has changes
// its slots and keeps its account, a new one is appended. Every other capacity stays as it is. A type
// without an account is an error when the runner has several accounts of it.
func ApplySlots(w *gen.RunnerWrite, set []SlotSetting) error {
	for _, s := range set {
		var ofType []int
		for i := range w.Capacity {
			if w.Capacity[i].AgentType == s.AgentType {
				ofType = append(ofType, i)
			}
		}
		if s.Account == "" {
			if len(ofType) > 1 {
				names := make([]string, 0, len(ofType))
				for _, i := range ofType {
					if a := w.Capacity[i].Account; a != nil {
						names = append(names, *a)
					}
				}
				return fmt.Errorf("the runner has several accounts of %s: %s. Name one, such as %s:%s=%d",
					s.AgentType, strings.Join(names, ", "), s.AgentType, names[0], s.Slots)
			}
			if len(ofType) == 1 {
				w.Capacity[ofType[0]].Slots = s.Slots
				continue
			}
			w.Capacity = append(w.Capacity, gen.RunnerCapacity{AgentType: s.AgentType, Slots: s.Slots})
			continue
		}
		account := s.Account
		i := slices.IndexFunc(w.Capacity, func(c gen.RunnerCapacity) bool {
			return c.AgentType == s.AgentType && c.Account != nil && *c.Account == account
		})
		switch {
		case i >= 0:
		case len(ofType) == 1 && w.Capacity[ofType[0]].Account == nil:
			// The only capacity of the type is written without its account. The server checks the name.
			i = ofType[0]
			w.Capacity[i].Account = &account
		default:
			// The server refuses an account the runner does not have.
			w.Capacity = append(w.Capacity, gen.RunnerCapacity{AgentType: s.AgentType, Account: &account})
			i = len(w.Capacity) - 1
		}
		w.Capacity[i].Slots = s.Slots
	}
	return nil
}

// ParseMetricsRange checks a range of the metrics. An empty text is the default, 24h.
func ParseMetricsRange(rng string) (string, error) {
	if rng == "" {
		return "24h", nil
	}
	if !slices.Contains(RunnerMetricsRanges, rng) {
		return "", fmt.Errorf("the range is %q: use %s", rng, strings.Join(RunnerMetricsRanges, ", "))
	}
	return rng, nil
}

// RunningSessions returns the sessions with a run that is starting or running, for one runner or for all.
func (c *Client) RunningSessions(ctx context.Context, runnerID *uuid.UUID) ([]gen.Session, error) {
	return c.ListSessions(ctx, SessionFilter{Running: true, RunnerID: runnerID}, maxRunningSessions)
}

// RunningSlots counts the runs in state starting or running per runner.
func RunningSlots(sessions []gen.Session) map[uuid.UUID]int {
	out := map[uuid.UUID]int{}
	for _, s := range sessions {
		for _, r := range s.Runs {
			if r.State == gen.RunStateStarting || r.State == gen.RunStateRunning {
				out[s.RunnerId]++
			}
		}
	}
	return out
}

// TotalSlots is the sum of the slots of all capacities of a runner.
func TotalSlots(r gen.Runner) int {
	n := 0
	for _, c := range r.Capacity {
		n += c.Slots
	}
	return n
}

// TaskRunner is the runner a task is bound to, as far as it could be read.
type TaskRunner struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name,omitempty"`
	Connected bool      `json:"connected"`
	// Known is false when the runner could not be read: only the ID is then set.
	Known bool `json:"-"`
}

// RunnerOfTask reads the runner of a task. It returns nil for a task without a runner. A runner that
// cannot be read gives its ID only, so a failed lookup never fails the caller.
func (c *Client) RunnerOfTask(ctx context.Context, t gen.Task) *TaskRunner {
	if t.RunnerId == nil {
		return nil
	}
	r, err := c.GetRunner(ctx, *t.RunnerId)
	if err != nil {
		// A deleted runner cannot be read any more: the task still has its name.
		out := &TaskRunner{ID: *t.RunnerId}
		if t.RunnerName != nil {
			out.Name = *t.RunnerName
		}
		return out
	}
	return &TaskRunner{ID: r.Id, Name: r.Name, Connected: r.Connected, Known: true}
}
