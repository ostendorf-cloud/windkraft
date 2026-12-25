// SPDX-License-Identifier: Elastic-2.0

package provider

import (
	"strings"
	"testing"
	"time"
)

// Every model of the catalog has a price or a reason why it has none. A new
// model fails here until it has one of the two.
func TestEveryModelHasAPriceOrAReason(t *testing.T) {
	t.Parallel()
	names := map[string]bool{}
	for name := range models {
		names[name] = true
	}
	for _, list := range knownModels {
		for _, name := range list {
			names[name] = true
		}
	}
	for name := range names {
		priced, without := len(prices[name]) > 0, unpriced[name] != ""
		if priced == without {
			t.Errorf("%s: priced %v, unpriced %v: want exactly one, in prices.go", name, priced, without)
		}
	}
	for name := range prices {
		if _, ok := models[name]; !ok {
			t.Errorf("%s has a price and is not in models", name)
		}
	}
	for name := range unpriced {
		if _, ok := models[name]; !ok {
			t.Errorf("%s is unpriced and is not in models", name)
		}
	}
}

func TestPriceEntries(t *testing.T) {
	t.Parallel()
	for name, entries := range prices {
		for i, p := range entries {
			if !strings.HasPrefix(p.Source, "https://") || p.Read.IsZero() {
				t.Errorf("%s: entry %d has no source or no read date", name, i)
			}
			if p.Input <= 0 || p.CacheRead <= 0 || p.Output <= 0 || p.CacheWrite < 0 {
				t.Errorf("%s: entry %d has a price that is not positive: %+v", name, i, p)
			}
			if i == 0 && !p.From.IsZero() {
				t.Errorf("%s: the first entry has a date", name)
			}
			if i > 0 && !p.From.After(entries[i-1].From) {
				t.Errorf("%s: entry %d does not come after the one before", name, i)
			}
		}
	}
}

func TestEstimateCost(t *testing.T) {
	t.Parallel()
	today := time.Date(2026, time.December, 25, 12, 0, 0, 0, time.UTC)
	lastDay := time.Date(2026, time.December, 31, 23, 59, 59, 0, time.UTC)
	newYear := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	const tooMany = 1_000_000_000_001
	tests := []struct {
		name                                 string
		model                                string
		at                                   time.Time
		input, cacheRead, cacheWrite, output int64
		want                                 int64
		ok                                   bool
	}{
		{"input, cache read and output", "gpt-6.3-astra", today, 1000, 10000, 0, 500, 32000, true},
		{"half a millionth rounds up", "gpt-6-luna", today, 5, 0, 0, 0, 1, true},
		{"less than half rounds down", "gpt-6-luna", today, 4, 0, 0, 0, 0, true},
		{"a written token has its price", "gpt-6.3-astra", today, 0, 0, 1000, 0, 10000, true},
		{"a written token without a write price", "gpt-5.5", today, 0, 0, 1000, 0, 5000, true},
		{"an effort suffix", "claude-opus-5-5-max", today, 1000, 0, 0, 0, 4000, true},
		{"the low effort of the pro model", "gemini-3.1-pro-low", today, 1000, 0, 0, 0, 2000, true},
		{"brackets and a date", " Claude-Sonnet-5-5-20261201[1m]", today, 1000, 0, 0, 0, 2000, true},
		{"the price of the last day", "gemini-3.8-flash-high", lastDay, 1000, 0, 0, 0, 750, true},
		{"the price of the new year", "gemini-3.8-flash-high", newYear, 1000, 0, 0, 0, 1500, true},
		{"no tokens", "gpt-6-sol", today, 0, 0, 0, 0, 0, true},
		{"the most tokens", "gpt-6-astra", today, tooMany - 1, tooMany - 1, tooMany - 1, tooMany - 1, 73_500_000_000_000, true},
		{"an unknown model", "gpt-9", today, 1000, 0, 0, 0, 0, false},
		{"a model without a price", "gemini-4-argon-low", today, 1000, 0, 0, 0, 0, false},
		{"too many tokens", "gpt-6-sol", today, 0, 0, 0, tooMany, 0, false},
		{"a count below zero", "gpt-6-sol", today, -1, 0, 0, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := EstimateCost(tt.model, tt.at, tt.input, tt.cacheRead, tt.cacheWrite, tt.output)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("EstimateCost = %d, %v; want %d, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}
