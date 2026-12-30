// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// Limits of the values in the frames of a runner. A value beyond its limit is
// cut or left out: the runner keeps a frame of a run and sends it again after
// every reconnect, so a frame is never a reason to close the connection when
// it decodes.
const (
	maxVersionLength  = 100
	maxProblems       = 20
	maxProblemLength  = 500
	maxBoundaryReason = 1000
	maxHelloRuns      = 1000
	maxHelloChecks    = 1000
	maxHelloSpaces    = 10000
	maxErrorLength    = 8000
	maxDetailLength   = 20000
	maxExitCodeAbs    = 1 << 16
	maxOutputSizeBits = 1 << 62
)

var errFrame = errors.New("invalid frame")

// parseFrame decodes a JSON frame of a runner. An unknown type returns a nil
// frame and no error: a newer runner may send more than this server knows. An
// error means the frame does not decode.
func parseFrame(data []byte) (any, error) {
	if len(data) > wire.MaxTextFrame {
		return nil, fmt.Errorf("%w: too large", errFrame)
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("%w: not JSON", errFrame)
	}
	var target any
	switch head.Type {
	// A runner can use no frame of a host: its connection ends.
	case hostwire.TypeHostSteps, hostwire.TypeHostFinished, hostwire.TypeHostCall:
		return nil, fmt.Errorf("%w: a frame of a host", errFrame)
	case wire.TypeHello:
		target = &wire.Hello{}
	case wire.TypeHeartbeat:
		target = &wire.Heartbeat{}
	case wire.TypeTokenWarning:
		target = &wire.TokenWarning{}
	case wire.TypeStarted:
		target = &wire.Started{}
	case wire.TypeRefused:
		target = &wire.Refused{}
	case wire.TypeReady:
		target = &wire.Ready{}
	case wire.TypeSecretCaught:
		target = &wire.SecretCaught{}
	case wire.TypeFinished:
		target = &wire.Finished{}
	case wire.TypePreReviewFinished:
		target = &gen.RunnerPreReviewFinished{}
	case wire.TypeCheckFinished:
		target = &wire.CheckFinished{}
	case wire.TypeCheckRepeat:
		target = &wire.CheckRepeat{}
	case wire.TypeCleanupFinished:
		target = &wire.CleanupFinished{}
	case wire.TypeSignInStatus:
		target = &wire.SignInStatus{}
	case wire.TypeSignInPrompt:
		target = &wire.SignInPrompt{}
	case wire.TypeSignInFinished:
		target = &wire.SignInFinished{}
	case wire.TypeConfirm:
		target = &wire.Confirm{}
	case wire.TypeRepositoryIndex:
		target = &wire.RepositoryIndex{}
	default:
		return nil, nil //nolint:nilnil // An unknown type is ignored on purpose.
	}
	if err := json.Unmarshal(data, target); err != nil {
		return nil, fmt.Errorf("%w: %s does not decode", errFrame, head.Type)
	}
	return target, nil
}

// clean makes a text safe to store: valid UTF-8, no NUL byte, at most limit
// characters.
func clean(s string, limit int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	s = strings.ReplaceAll(s, "\x00", "")
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit])
	}
	return s
}

// helloContent is the usable part of a hello.
type helloContent struct {
	Version    string
	AgentTypes []string
	Problems   []string
	Runs       []wire.RunReport
	Checks     []uuid.UUID
	Workspaces []uuid.UUID
	ReadyCheck bool
	Accounts   bool
	// ChecksCleanup tells that the runner checks a workspace before it removes it.
	ChecksCleanup bool
	Publication   bool
	PreReview     bool
	// ReportsRepositories tells that Repositories is the list of the runner. Empty then
	// means every repository.
	ReportsRepositories bool
	Repositories        []string
	// BoundaryState and BoundaryReason are nil when the runner says nothing.
	BoundaryState  *string
	BoundaryReason *string
	// Platform is nil when the hello names none this server knows.
	Platform *string
}

// readHelloContent keeps what is usable in a hello: texts are cleaned and cut,
// lists are cut, entries that make no sense are left out, and agent types are
// filtered to the ones this server knows, without duplicates.
func readHelloContent(h *wire.Hello) helloContent {
	out := helloContent{
		Version: clean(h.Version, maxVersionLength), ReadyCheck: h.ReadyCheck, Accounts: slices.Contains(h.Features, wire.FeatureAccounts),
		Publication:   slices.Contains(h.Features, wire.FeaturePublication),
		PreReview:     slices.Contains(h.Features, wire.TypePreReview),
		ChecksCleanup: slices.Contains(h.Features, wire.FeatureCheckedCleanup),
	}
	out.BoundaryState, out.BoundaryReason = readBoundary(h.Boundary)
	out.Repositories, out.ReportsRepositories = readRepositories(h)
	out.Platform = readPlatform(h.Platform)
	for _, p := range h.Problems {
		if len(out.Problems) == maxProblems {
			break
		}
		out.Problems = append(out.Problems, clean(p, maxProblemLength))
	}
	for _, r := range h.Runs {
		if len(out.Runs) == maxHelloRuns {
			break
		}
		if r.RunID != uuid.Nil && (r.State == wire.RunRunning || r.State == wire.RunFinished) {
			out.Runs = append(out.Runs, r)
		}
	}
	out.Checks = idsOf(h.Checks, maxHelloChecks)
	out.Workspaces = idsOf(h.Workspaces, maxHelloSpaces)
	for i, t := range h.AgentTypes {
		if i >= 100 {
			break
		}
		if t.Valid() && !contains(out.AgentTypes, string(t)) {
			out.AgentTypes = append(out.AgentTypes, string(t))
		}
	}
	return out
}

// readRepositories returns the list of a hello, and false when it does not report one the
// server can read. No entry is dropped on its own: a list without entries allows everything.
func readRepositories(h *wire.Hello) ([]string, bool) {
	if !slices.Contains(h.Features, wire.FeatureRepositories) || len(h.AllowedRepositories) > wire.MaxAllowedRepositories ||
		wire.ValidatePolicy(wire.Policy{Repositories: h.AllowedRepositories}) != nil {
		return nil, false
	}
	return h.AllowedRepositories, true
}

// readPlatform keeps the platform when it is one this server knows.
func readPlatform(platform string) *string {
	if !gen.RunnerPlatform(platform).Valid() {
		return nil
	}
	return &platform
}

// readBoundary keeps the state of the box when it is one this server knows, and
// its reason cut to the limit. An active box has no reason.
func readBoundary(b *wire.Boundary) (state, reason *string) {
	if b == nil {
		return nil, nil
	}
	switch gen.RunnerBoundaryState(b.State) {
	case gen.RunnerBoundaryStateActive:
		return &b.State, nil
	case gen.RunnerBoundaryStateOff, gen.RunnerBoundaryStateUnavailable:
		if text := clean(b.Reason, maxBoundaryReason); text != "" {
			return &b.State, &text
		}
		return &b.State, nil
	}
	return nil, nil
}

func idsOf(in []uuid.UUID, limit int) []uuid.UUID {
	var out []uuid.UUID
	for _, id := range in {
		if len(out) == limit {
			break
		}
		if id != uuid.Nil {
			out = append(out, id)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// note joins two texts for the error of a run.
func note(existing *string, text string) *string {
	if existing == nil || *existing == "" {
		return &text
	}
	joined := clean(*existing+"; "+text, maxErrorLength)
	return &joined
}

// normalizeFinished makes a finished frame fit what the engine takes. It never
// refuses the frame: a result that is not valid text or too large is left out
// and the error of the run says so. It returns false for a frame that names
// no run.
func normalizeFinished(f *wire.Finished) bool {
	if f.RunID == uuid.Nil {
		return false
	}
	if f.OutputSize < 0 || f.OutputSize > maxOutputSizeBits {
		f.OutputSize = 0
		f.Error = note(f.Error, "the output size is not valid")
	}
	if f.ExitCode != nil && (*f.ExitCode < -maxExitCodeAbs || *f.ExitCode > maxExitCodeAbs) {
		f.ExitCode = nil
		f.Error = note(f.Error, "the exit code is not valid")
	}
	if f.Error != nil {
		e := clean(*f.Error, maxErrorLength)
		f.Error = &e
	}
	clampUsage(f.Usage)
	if f.Result != nil {
		switch {
		case len(*f.Result) > wire.MaxResultSize:
			f.Result = nil
			f.Error = note(f.Error, "the result is too large")
		case !utf8.ValidString(*f.Result) || strings.ContainsRune(*f.Result, 0):
			f.Result = nil
			f.Error = note(f.Error, "the result is not valid text")
		}
	}
	return true
}

// clampUsage cuts the lists of a usage report to their limits. The numbers are
// checked when the report is stored: a report that is not valid is dropped
// there, as a whole, and the run is reported without it.
func clampUsage(u *wire.Usage) {
	if u == nil {
		return
	}
	if len(u.Models) > usage.MaxModels {
		u.Models = u.Models[:usage.MaxModels]
	}
	if len(u.Events) > usage.MaxEvents {
		u.Events = u.Events[:usage.MaxEvents]
	}
	u.CleanText()
}

// normalizeCheckFinished makes a check_finished frame fit what the engine
// takes. An outcome the server does not know counts as an error of the check.
// It returns false for a frame that names no check.
func normalizeCheckFinished(f *wire.CheckFinished) bool {
	if f.CheckID == uuid.Nil {
		return false
	}
	switch f.Outcome {
	case wire.OutcomeOK, wire.OutcomeFailed, wire.OutcomeTimeout, wire.OutcomeError:
	default:
		f.Outcome = wire.OutcomeError
		f.Detail = "the runner reported an unknown outcome. " + f.Detail
	}
	f.Detail = clean(f.Detail, maxDetailLength)
	f.Conflict = f.Conflict && f.Outcome == wire.OutcomeFailed
	// Lines that cannot be stored are dropped, not the answer of the check.
	if l := f.ChangedLines; l != nil && (f.Outcome != wire.OutcomeOK || !storableLines(l.Added) || !storableLines(l.Removed)) {
		f.ChangedLines = nil
	}
	return true
}

// storableLines tells whether a count of lines fits its column.
func storableLines(n int64) bool { return n >= 0 && n <= math.MaxInt32 }

// normalizeCheckRepeat bounds the names of a check_repeat frame and drops the
// empty ones. It returns false for a frame that names no check.
func normalizeCheckRepeat(f *wire.CheckRepeat) bool {
	if f.CheckID == uuid.Nil {
		return false
	}
	var names []string
	for _, name := range f.Checks {
		if len(names) == wire.MaxRepeatChecks {
			break
		}
		if name = clean(name, wire.MaxRepeatCheckName); name != "" {
			names = append(names, name)
		}
	}
	f.Checks = names
	return true
}

// normalizeMetrics keeps the values of a heartbeat that are inside their
// limits and drops the others, so a frame with a wrong value is never a reason
// to close the connection. It returns false when nothing is left.
func normalizeMetrics(m *wire.Metrics) (usagestore.Sample, bool) {
	if m == nil {
		return usagestore.Sample{}, false
	}
	var out usagestore.Sample
	if v := m.CPUPercent; v != nil && !math.IsNaN(*v) && *v >= 0 && *v <= 100 {
		out.CPUPercent = v
	}
	nonNegative := func(v *int64) *int64 {
		if v == nil || *v < 0 {
			return nil
		}
		return v
	}
	out.MemoryUsedBytes, out.MemoryTotalBytes = nonNegative(m.MemoryUsedBytes), nonNegative(m.MemoryTotalBytes)
	out.DiskUsedBytes, out.DiskTotalBytes = nonNegative(m.DiskUsedBytes), nonNegative(m.DiskTotalBytes)
	out.UptimeSeconds = nonNegative(m.UptimeSeconds)
	// Used more than the total makes no sense: both are left out.
	if out.MemoryUsedBytes != nil && out.MemoryTotalBytes != nil && *out.MemoryUsedBytes > *out.MemoryTotalBytes {
		out.MemoryUsedBytes, out.MemoryTotalBytes = nil, nil
	}
	if out.DiskUsedBytes != nil && out.DiskTotalBytes != nil && *out.DiskUsedBytes > *out.DiskTotalBytes {
		out.DiskUsedBytes, out.DiskTotalBytes = nil, nil
	}
	empty := out == usagestore.Sample{}
	return out, !empty
}
