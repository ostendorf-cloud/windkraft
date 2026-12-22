// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// errStalePass tells that the runner did not merge or edit: the limit of GitHub
// made it wait, so what it read before may no longer hold.
var errStalePass = errors.New("the API limit of GitHub delayed the merge")

// errAtLimit tells that GitHub refused a call that is not waited for.
var errAtLimit = errors.New("the API limit of GitHub refused the call")

// limitTexts are what gh writes to stderr when GitHub refuses a call for one of
// its API limits, in lower case.
var limitTexts = []string{"api rate limit exceeded", "api rate limit already exceeded", "secondary rate limit"}

// limiter waits for the API limit of GitHub for one check. Its Exec repeats a
// refused call after the wait, and it holds the timeout of the check, which
// stands still while the check waits.
type limiter struct {
	opts    Options
	exec    Exec
	onLimit func(until time.Time)

	timer *time.Timer
	// left is what is left of the timeout, counted from since.
	left  time.Duration
	since time.Time

	// waited is the time spent waiting for the limit so far.
	waited time.Duration
	// calls and writes count the waits without a time named by GitHub since
	// the last call, and since the last merge or edit, that was not refused.
	calls, writes int

	// passWaited tells that a call of the current merge pass had to wait.
	passWaited bool
	// head is the head commit the current merge pass is about to merge.
	head string
	// restart tells that a merge or an edit was not made, so the merge has to
	// start again from the top.
	restart bool
	// ended tells that the check has ended: nothing is waited for anymore.
	ended bool
}

// startTimeout calls end when the timeout of the check has passed.
func (l *limiter) startTimeout(timeout time.Duration, end func()) {
	l.left, l.since = timeout, time.Now()
	l.timer = time.AfterFunc(timeout, end)
}

func (l *limiter) stop() { l.timer.Stop() }

func (l *limiter) startPass() { l.passWaited, l.head, l.restart = false, "", false }

// exhausted tells that the waits used up the time that does not count toward
// the timeout.
func (l *limiter) exhausted() bool { return l.waited >= l.maxWait() }

func (l *limiter) maxWait() time.Duration {
	if l.opts.LimitMaxWait > 0 {
		return l.opts.LimitMaxWait
	}
	return 6 * time.Hour
}

// run is the Exec of the check.
func (l *limiter) run(ctx context.Context, name string, args ...string) (Output, error) {
	if l.ended {
		out, err := l.exec(ctx, name, args...)
		if err == nil && limited(name, out) {
			return Output{}, errAtLimit
		}
		return out, err
	}
	// A merge and an edit of the text of a pull request rest on what was read
	// before them. After a wait that may no longer hold, so neither is made or
	// repeated: the merge starts again from the top.
	once := madeOnce(name, args)
	if once && l.passWaited {
		l.restart = true
		return Output{}, errStalePass
	}
	for {
		out, err := l.exec(ctx, name, args...)
		if err != nil {
			return out, err
		}
		if !limited(name, out) {
			l.calls = 0
			if once {
				l.writes = 0
			}
			return out, nil
		}
		attempts := &l.calls
		if once {
			attempts = &l.writes
		}
		if err := l.wait(ctx, attempts); err != nil {
			return Output{}, err
		}
		if once {
			l.restart = true
			return Output{}, errStalePass
		}
	}
}

// madeOnce tells a call that is never repeated in place: gh pr merge, and the
// PATCH that replaces the text of a pull request. gh pr merge --disable-auto
// merges nothing and is not one of them.
func madeOnce(name string, args []string) bool {
	if name != "gh" || len(args) < 2 {
		return false
	}
	merge := args[0] == "pr" && args[1] == "merge" && !slices.Contains(args, "--disable-auto")
	return merge || args[0] == "api" && slices.Contains(args, "PATCH")
}

// limited reads stderr only: stdout can hold the text of a pull request or the
// name of a check.
func limited(name string, out Output) bool {
	if name != "gh" || out.ExitCode == 0 {
		return false
	}
	stderr := strings.ToLower(out.Stderr)
	for _, text := range limitTexts {
		if strings.Contains(stderr, text) {
			return true
		}
	}
	return false
}

// wait waits until GitHub takes calls again. Without a time from GitHub the
// pause grows with attempts.
func (l *limiter) wait(ctx context.Context, attempts *int) error {
	var pause time.Duration
	if reset, ok := l.reset(ctx); ok {
		pause = max(time.Until(reset), l.opts.LimitMinWait)
		if l.opts.LimitJitter > 0 {
			pause += rand.N(l.opts.LimitJitter) //nolint:gosec // spreads checks over time, no secret
		}
	} else {
		pause = l.backoff(*attempts)
		*attempts++
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	l.passWaited = true
	if l.onLimit != nil {
		l.onLimit(time.Now().Add(pause))
		defer l.onLimit(time.Time{})
	}
	return l.pause(ctx, pause)
}

// pause sleeps. The timeout of the check stands still for as much of the pause
// as the maximum allows.
func (l *limiter) pause(ctx context.Context, d time.Duration) error {
	free := max(min(d, l.maxWait()-l.waited), 0)
	start := time.Now()
	defer func() { l.waited += time.Since(start) }()
	if free > 0 {
		if !l.timer.Stop() {
			// The timeout passed: its end cancels ctx.
			<-ctx.Done()
			return ctx.Err()
		}
		l.left -= time.Since(l.since)
		ok := sleep(ctx, free)
		l.since = time.Now()
		l.timer.Reset(l.left)
		if !ok {
			return ctx.Err()
		}
	}
	if d > free && !sleep(ctx, d-free) {
		return ctx.Err()
	}
	return nil
}

func (l *limiter) backoff(attempts int) time.Duration {
	pause, most := l.opts.LimitBackoff, l.opts.LimitBackoffMax
	if pause <= 0 {
		pause = time.Minute
	}
	if most <= 0 {
		most = 15 * time.Minute
	}
	for range attempts {
		if pause >= most {
			break
		}
		pause *= 2
	}
	return min(pause, most)
}

// reset asks GitHub when the used up limit starts again. The call costs
// nothing. It reports false when GitHub names no used up limit, as for a
// secondary limit, and when the call fails.
func (l *limiter) reset(ctx context.Context) (time.Time, bool) {
	out, err := l.exec(ctx, "gh", "api", "rate_limit")
	if err != nil || out.ExitCode != 0 {
		return time.Time{}, false
	}
	type resource struct {
		Remaining *int  `json:"remaining"`
		Reset     int64 `json:"reset"`
	}
	var body struct {
		Resources struct {
			Core    resource `json:"core"`
			GraphQL resource `json:"graphql"`
		} `json:"resources"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &body); err != nil {
		return time.Time{}, false
	}
	var latest int64
	for _, r := range []resource{body.Resources.Core, body.Resources.GraphQL} {
		if r.Remaining != nil && *r.Remaining == 0 {
			latest = max(latest, r.Reset)
		}
	}
	return time.Unix(latest, 0), latest > 0
}
