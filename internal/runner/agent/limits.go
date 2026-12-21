// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Limit is one limit of an account as its program reports it. Nothing is
// guessed: a limit the program does not show has no percent and a reason.
type Limit = wire.Limit

// The windows every adapter reports first. A limit of one model is
// "model:<name>".
const (
	WindowFiveHour = "five_hour"
	WindowWeek     = "week"
	WindowModel    = "model:"
)

// unavailable returns the two main windows without a value, with a reason.
func unavailable(reason string) []Limit {
	return []Limit{{Window: WindowFiveHour, Unavailable: reason}, {Window: WindowWeek, Unavailable: reason}}
}

// leftFromUsed turns a used share into the share that is left, rounded down to a whole
// percent and kept between 0 and 100.
func leftFromUsed(used float64) int {
	left := int(100 - used + 0.5)
	return max(0, min(100, left))
}

// at returns a pointer to a time.
func at(t time.Time) *time.Time { return &t }
