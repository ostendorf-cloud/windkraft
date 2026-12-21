// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"context"
	"encoding/json"
	"math"
	"os/exec"
	"sync"
	"time"
)

// quotaRefresh is how often `agy usage` runs at most. The heartbeat asks every 15 seconds.
const quotaRefresh = 5 * time.Minute

type quotaEntry struct {
	at    time.Time
	value *int
}

var (
	quotaMu    sync.Mutex
	quotaCache = map[string]quotaEntry{}
)

// Quota asks `agy usage --json` for the quota that is left. The command calls no model and
// costs nothing. It returns nil when the program is not signed in, does not answer or shows
// no bucket. The answer is kept for five minutes, also when it is nil, so a host that is not
// signed in does not start the program at every heartbeat.
func (a Antigravity) Quota(ctx context.Context) *int {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	if e, ok := quotaCache[a.Binary]; ok && time.Since(e.at) < quotaRefresh {
		return e.value
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var value *int
	if out, err := exec.CommandContext(cctx, a.Binary, "usage", "--json").Output(); err == nil { //nolint:gosec // The program is the one of the adapter.
		value = ParseAntigravityUsage(out)
	}
	quotaCache[a.Binary] = quotaEntry{at: time.Now(), value: value}
	return value
}

type usageOutput struct {
	Status  string `json:"status"`
	Command struct {
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					RemainingFraction *float64 `json:"remaining_fraction"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// geminiGroup is the group of the models the adapter starts: the Gemini models. The group of
// Claude and GPT models has a separate quota that this adapter does not use.
const geminiGroup = "Gemini Models"

// ParseAntigravityUsage reads the output of `agy usage --json` and returns the share of the
// quota that is left in percent: the smallest remaining fraction of the buckets of the Gemini
// models, rounded down. The weekly and the five hour bucket both limit a run. It returns nil
// when the status is not SUCCESS or no bucket of the group has a value.
func ParseAntigravityUsage(raw []byte) *int {
	var u usageOutput
	if err := json.Unmarshal(raw, &u); err != nil || u.Status != "SUCCESS" {
		return nil
	}
	lowest := math.Inf(1)
	for _, g := range u.Command.Data.Groups {
		if g.Name != geminiGroup {
			continue
		}
		for _, b := range g.Buckets {
			if b.RemainingFraction != nil && *b.RemainingFraction >= 0 && *b.RemainingFraction <= 1 {
				lowest = math.Min(lowest, *b.RemainingFraction)
			}
		}
	}
	if math.IsInf(lowest, 1) {
		return nil
	}
	percent := int(math.Floor(lowest*100 + 1e-9))
	return &percent
}
