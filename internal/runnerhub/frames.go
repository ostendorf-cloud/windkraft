// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Limits of the values in the frames of a runner.
const (
	maxVersionLength  = 100
	maxProblems       = 20
	maxProblemLength  = 500
	maxHelloRuns      = 1000
	maxHelloChecks    = 1000
	maxHelloSpaces    = 10000
	maxErrorLength    = 8000
	maxDetailLength   = 4000
	maxExitCodeAbs    = 1 << 16
	maxOutputSizeBits = 1 << 62
)

var errFrame = errors.New("invalid frame")

// parseFrame decodes a JSON frame of a runner. An unknown type returns a nil
// frame and no error: a newer runner may send more than this server knows.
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
	case wire.TypeHello:
		target = &wire.Hello{}
	case wire.TypeHeartbeat:
		target = &wire.Heartbeat{}
	case wire.TypeStarted:
		target = &wire.Started{}
	case wire.TypeFinished:
		target = &wire.Finished{}
	case wire.TypeCheckFinished:
		target = &wire.CheckFinished{}
	case wire.TypeCleanupFinished:
		target = &wire.CleanupFinished{}
	default:
		return nil, nil //nolint:nilnil // An unknown type is ignored on purpose.
	}
	if err := json.Unmarshal(data, target); err != nil {
		return nil, fmt.Errorf("%w: %s does not decode", errFrame, head.Type)
	}
	return target, nil
}

// cleanText reports whether a text is valid UTF-8 without a NUL byte, and not
// longer than max characters.
func cleanText(s string, limit int) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= limit
}

// checkHello validates the hello and returns its agent types filtered to the
// ones this server knows, without duplicates.
func checkHello(h *wire.Hello) ([]string, error) {
	switch {
	case !cleanText(h.Version, maxVersionLength):
		return nil, fmt.Errorf("%w: version", errFrame)
	case len(h.Problems) > maxProblems:
		return nil, fmt.Errorf("%w: too many problems", errFrame)
	case len(h.Runs) > maxHelloRuns, len(h.Checks) > maxHelloChecks, len(h.Workspaces) > maxHelloSpaces:
		return nil, fmt.Errorf("%w: too many entries", errFrame)
	case len(h.AgentTypes) > 100:
		return nil, fmt.Errorf("%w: too many agent types", errFrame)
	}
	for _, p := range h.Problems {
		if !cleanText(p, maxProblemLength) {
			return nil, fmt.Errorf("%w: problem", errFrame)
		}
	}
	for _, r := range h.Runs {
		if r.RunID == uuid.Nil || (r.State != wire.RunRunning && r.State != wire.RunFinished) {
			return nil, fmt.Errorf("%w: run", errFrame)
		}
	}
	for _, id := range append(append([]uuid.UUID{}, h.Checks...), h.Workspaces...) {
		if id == uuid.Nil {
			return nil, fmt.Errorf("%w: id", errFrame)
		}
	}
	var types []string
	for _, t := range h.AgentTypes {
		if t.Valid() && !contains(types, string(t)) {
			types = append(types, string(t))
		}
	}
	return types, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// checkFinished validates a finished frame.
func checkFinished(f *wire.Finished) error {
	switch {
	case f.RunID == uuid.Nil:
		return fmt.Errorf("%w: run_id", errFrame)
	case f.OutputSize < 0 || f.OutputSize > maxOutputSizeBits:
		return fmt.Errorf("%w: output_size", errFrame)
	case f.ExitCode != nil && (*f.ExitCode < -maxExitCodeAbs || *f.ExitCode > maxExitCodeAbs):
		return fmt.Errorf("%w: exit_code", errFrame)
	case f.Result != nil && (len(*f.Result) > wire.MaxResultSize || !utf8.ValidString(*f.Result) || strings.ContainsRune(*f.Result, 0)):
		return fmt.Errorf("%w: result", errFrame)
	case f.Error != nil && !cleanText(*f.Error, maxErrorLength):
		return fmt.Errorf("%w: error", errFrame)
	}
	return nil
}

// checkCheckFinished validates a check_finished frame.
func checkCheckFinished(f *wire.CheckFinished) error {
	switch f.Outcome {
	case wire.OutcomeOK, wire.OutcomeFailed, wire.OutcomeTimeout, wire.OutcomeError:
	default:
		return fmt.Errorf("%w: outcome", errFrame)
	}
	if f.CheckID == uuid.Nil || !cleanText(f.Detail, maxDetailLength) {
		return fmt.Errorf("%w: check", errFrame)
	}
	return nil
}

// usageLimitUntil is the reset time of a usage limit, only when the run ended at one.
func usageLimitUntil(f *wire.Finished) *time.Time {
	if !f.UsageLimit {
		return nil
	}
	return f.UsageLimitUtil
}
