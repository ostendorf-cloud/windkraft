// SPDX-License-Identifier: Elastic-2.0

// Package ops holds what an operation on a host is made of: the steps, how a step reaches the
// machine, the system check and what the server says to it. It links no database, engine or hub,
// because the program on a host runs these steps itself.
package ops

import (
	"context"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Session is what the steps of one operation share.
type Session struct {
	// Remote is set by the step that connects.
	Remote Remote
}

// alreadyDone is how a check words that nothing was to apply. The checks use
// this exact text, with the space before it, so that Run can remove it.
const alreadyDone = " (already done)"

// Step is one unit of an operation. Check says whether it is done. A step with
// an Apply that is not done runs Apply and checks again. A step without Apply
// that is not done fails. The check after Apply words its message like a check
// that found the step done, so Run removes alreadyDone from it.
type Step struct {
	// Key is the stable name of the step. The web app shows a text for it.
	Key string
	// Check returns whether the step holds and a message for the person: what is
	// the case, or what is wrong and what to do. A non nil error is a failure of
	// the check itself, for example a lost connection.
	Check func(ctx context.Context, s *Session) (ok bool, message string, err error)
	// Apply makes the step true. It is nil for the steps of a check.
	Apply func(ctx context.Context, s *Session) error
	// KeepMessage says that Apply writes the message itself, so Run leaves it as
	// it is.
	KeepMessage bool
}

// Run runs the steps in order and stops at the first failure. It calls report
// with the full list after every change. The later steps stay pending. It
// returns whether every step succeeded.
func Run(ctx context.Context, steps []Step, s *Session, now func() time.Time, report func([]gen.HostStep)) bool {
	results := Pending(steps)
	report(results)
	for i, st := range steps {
		start := now().UTC()
		results[i].State, results[i].StartedAt = gen.HostStepState("running"), &start
		report(results)
		ok, msg := runStep(ctx, st, s)
		end := now().UTC()
		results[i].Message, results[i].EndedAt = msg, &end
		if ok {
			results[i].State = "succeeded"
			report(results)
			continue
		}
		results[i].State = "failed"
		for j := i + 1; j < len(results); j++ {
			results[j].State = "skipped"
		}
		report(results)
		return false
	}
	return true
}

// Pending lists the steps as not started.
func Pending(steps []Step) []gen.HostStep {
	out := make([]gen.HostStep, len(steps))
	for i, st := range steps {
		out[i] = gen.HostStep{Key: st.Key, State: "pending"}
	}
	return out
}

func runStep(ctx context.Context, st Step, s *Session) (bool, string) {
	ok, msg, err := st.Check(ctx, s)
	if err != nil {
		return false, "The step could not run: " + err.Error()
	}
	if ok || st.Apply == nil {
		return ok, msg
	}
	if err := st.Apply(ctx, s); err != nil {
		return false, "The step failed: " + err.Error()
	}
	ok, msg, err = st.Check(ctx, s)
	if err != nil {
		return false, "The step could not run: " + err.Error()
	}
	if ok && !st.KeepMessage {
		msg = strings.ReplaceAll(msg, alreadyDone, "")
	}
	return ok, msg
}
