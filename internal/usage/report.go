// SPDX-License-Identifier: Elastic-2.0

package usage

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Limits of a report. The runner stays inside them; the server enforces them
// again on what it reads.
const (
	// MaxModels is the most models a report names.
	MaxModels = 50
	// MaxModelLength is the longest model name, in bytes.
	MaxModelLength = 200
	// MaxIDLength is the longest request id, in bytes.
	MaxIDLength = 200
)

// Report is the usage of one run as the runner sends it: the sums and, while
// the frame is small enough, the single requests.
type Report struct {
	// Requests counts every request of the run, also those beyond MaxEvents.
	Requests int64 `json:"requests"`
	// CostedRequests counts the requests that carry a cost.
	CostedRequests      int64 `json:"costed_requests"`
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheReadTokens     int64 `json:"cache_read_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	// CostMicros sums the requests that report a cost, in millionths of a US
	// dollar at list price.
	CostMicros int64 `json:"cost_micros"`
	// Models holds the names of the models that answered, sorted. A request
	// without a model adds none.
	Models []string `json:"models"`
	// Events are the single requests. It can hold fewer than Requests.
	Events []Event `json:"events,omitempty"`
}

// Add counts one request in the sums. It does not keep the request.
func (r *Report) Add(e Event) {
	r.Requests++
	if e.CostMicros != nil {
		r.CostedRequests++
		r.CostMicros = addSat(r.CostMicros, *e.CostMicros)
	}
	r.InputTokens = addSat(r.InputTokens, e.InputTokens)
	r.OutputTokens = addSat(r.OutputTokens, e.OutputTokens)
	r.CacheReadTokens = addSat(r.CacheReadTokens, e.CacheReadTokens)
	r.CacheCreationTokens = addSat(r.CacheCreationTokens, e.CacheCreationTokens)
	if e.Model == "" {
		return
	}
	i := sort.SearchStrings(r.Models, e.Model)
	if (i == len(r.Models) || r.Models[i] != e.Model) && len(r.Models) < MaxModels {
		r.Models = append(r.Models, "")
		copy(r.Models[i+1:], r.Models[i:])
		r.Models[i] = e.Model
	}
}

// CleanText removes text PostgreSQL cannot store without losing token sums.
func (r *Report) CleanText() {
	r.Models = slices.DeleteFunc(r.Models, invalidText)
	for i := range r.Events {
		r.Events[i].cleanText()
	}
}

func invalidText(s string) bool {
	return strings.IndexByte(s, 0) >= 0 || !utf8.ValidString(s)
}

func (e *Event) cleanText() {
	if invalidText(e.RequestID) {
		// Keep repeated exports distinguishable from other requests.
		e.RequestID = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(e.RequestID)))
	}
	for _, field := range []*string{&e.Model, &e.QuerySource, &e.Speed} {
		if invalidText(*field) {
			*field = ""
		}
	}
}

// Valid tells whether a report from a runner is inside its limits. A report
// that is not valid is dropped as a whole, so no sum is half true.
func (r *Report) Valid() bool {
	for _, n := range []int64{
		r.Requests, r.CostedRequests, r.InputTokens, r.OutputTokens,
		r.CacheReadTokens, r.CacheCreationTokens, r.CostMicros,
	} {
		if n < 0 {
			return false
		}
	}
	if r.CostedRequests > r.Requests || int64(len(r.Events)) > r.Requests {
		return false
	}
	if len(r.Models) > MaxModels || len(r.Events) > MaxEvents {
		return false
	}
	for _, m := range r.Models {
		if m == "" || len(m) > MaxModelLength {
			return false
		}
	}
	for _, e := range r.Events {
		if !e.valid() {
			return false
		}
	}
	return true
}

// valid checks what the table of requests demands of a row.
func (e Event) valid() bool {
	if e.RequestID == "" || len(e.RequestID) > MaxIDLength || len(e.Model) > MaxModelLength {
		return false
	}
	if len(e.QuerySource) > MaxModelLength || len(e.Speed) > MaxModelLength {
		return false
	}
	for _, n := range []int64{e.InputTokens, e.OutputTokens, e.CacheReadTokens, e.CacheCreationTokens} {
		if n < 0 {
			return false
		}
	}
	return (e.CostMicros == nil || *e.CostMicros >= 0) && (e.DurationMS == nil || *e.DurationMS >= 0)
}

func addSat(a, b int64) int64 {
	const maxInt64 = 1<<63 - 1
	if b > 0 && a > maxInt64-b {
		return maxInt64
	}
	return a + b
}

// WeightedTokens rounds the relative cost once for the whole run. Split off
// whole units before multiplying so that even a saturated report fits.
func (r Report) WeightedTokens() int64 {
	n := addSat(r.InputTokens, r.CacheCreationTokens)
	n = addSat(n, r.CacheCreationTokens/4)
	n = addSat(n, r.CacheReadTokens/20)
	n = addSat(n, (5*(r.CacheCreationTokens%4)+r.CacheReadTokens%20+10)/20)
	for range 5 {
		n = addSat(n, r.OutputTokens)
	}
	return n
}

// StoredWeight uses the same units as the runner for a row with reported usage.
func StoredWeight(input, write, read, output *int64) int64 {
	value := func(n *int64) int64 {
		if n == nil {
			return 0
		}
		return *n
	}
	return Report{InputTokens: value(input), CacheCreationTokens: value(write), CacheReadTokens: value(read), OutputTokens: value(output)}.WeightedTokens()
}
