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

// RunnerWrite copies the fields of a read runner that a write takes: the name, the account, whether it is
// enabled, whether its runs read, and every capacity with its slots.
func RunnerWrite(r gen.Runner) gen.RunnerWrite {
	w := gen.RunnerWrite{
		Name:       r.Name,
		Account:    r.Account,
		Enabled:    r.Enabled,
		ReadAccess: r.ReadAccess,
		Capacity:   make([]gen.RunnerCapacity, 0, len(r.Capacity)),
	}
	for _, c := range r.Capacity {
		// A capacity that stays keeps its account on the server: the account of an agent type is set with
		// `providers attach`.
		w.Capacity = append(w.Capacity, gen.RunnerCapacity{AgentType: c.AgentType, Slots: c.Slots})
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

// SlotSetting is the number of slots of one agent type.
type SlotSetting struct {
	AgentType gen.AgentType
	Slots     int
}

// ParseSlots reads settings such as claude=2. A value may hold a comma list. An unknown agent type,
// a number outside 0 to 50 and a type twice are errors.
func ParseSlots(values []string) ([]SlotSetting, error) {
	var out []SlotSetting
	seen := map[gen.AgentType]bool{}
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
			t := gen.AgentType(strings.TrimSpace(name))
			if !t.Valid() {
				return nil, fmt.Errorf("the agent type %q is unknown: use %s", t, agentTypeList())
			}
			slots, err := strconv.Atoi(strings.TrimSpace(n))
			if err != nil || slots < 0 || slots > MaxSlots {
				return nil, fmt.Errorf("the slots of %s are %q: use a whole number from 0 to %d", t, n, MaxSlots)
			}
			if seen[t] {
				return nil, fmt.Errorf("the agent type %s is named twice", t)
			}
			seen[t] = true
			out = append(out, SlotSetting{AgentType: t, Slots: slots})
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

// ApplySlots sets the slots of the named agent types. A type the runner has changes its slots and
// keeps its account, a new type is appended. Every other capacity stays as it is.
func ApplySlots(w *gen.RunnerWrite, set []SlotSetting) {
	for _, s := range set {
		found := false
		for i := range w.Capacity {
			if w.Capacity[i].AgentType == s.AgentType {
				w.Capacity[i].Slots = s.Slots
				found = true
			}
		}
		if !found {
			w.Capacity = append(w.Capacity, gen.RunnerCapacity{AgentType: s.AgentType, Slots: s.Slots})
		}
	}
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
