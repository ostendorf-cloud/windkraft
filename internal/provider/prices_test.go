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

func TestSplitCost(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, time.December, 25, 12, 0, 0, 0, time.UTC)
	for name, tt := range map[string]struct {
		model  string
		tokens [4]int64 // input, cache read, cache write, output
		cost   int64
		want   Split
	}{
		"the recorded request, a write for 1 hour": {
			"claude-haiku-5-5",
			[4]int64{2, 3546, 4168, 4},
			871,
			Split{Input: 0, CacheRead: 36, CacheWrite: 833, Output: 2, Saved: -97},
		},
		"a write for 5 minutes": {
			"claude-sonnet-5-5",
			[4]int64{0, 0, 10000, 100},
			26000,
			Split{CacheWrite: 25000, Output: 1000, Saved: -5000},
		},
		"no write": {
			"claude-opus-5-5",
			[4]int64{1000, 100000, 0, 500},
			34000,
			Split{Input: 4000, CacheRead: 20000, Output: 10000, Saved: 380000},
		},
		"fast mode, twice the price": {
			"claude-opus-5-5",
			[4]int64{1000, 100000, 0, 500},
			68000,
			Split{Input: 8000, CacheRead: 40000, Output: 20000, Saved: 760000},
		},
		"estimated": {
			"gpt-6.3-astra",
			[4]int64{1000, 10000, 0, 500},
			32000,
			Split{Input: 8000, CacheRead: 4000, Output: 20000, Saved: 76000},
		},
		"a cost of 0": {
			"gpt-6.3-astra",
			[4]int64{1000, 10000, 0, 500},
			0,
			Split{},
		},
	} {
		got, ok := SplitCost(tt.model, at, tt.tokens[0], tt.tokens[1], tt.tokens[2], tt.tokens[3], tt.cost)
		if !ok || got != tt.want {
			t.Errorf("%s: SplitCost = %+v, %v; want %+v", name, got, ok, tt.want)
		}
	}
	for name, ok := range map[string]bool{
		"a model without a price": second(SplitCost("gemini-4-argon", at, 1, 1, 1, 1, 5)),
		"no tokens":               second(SplitCost("gpt-6.3-astra", at, 0, 0, 0, 0, 5)),
		"too many tokens":         second(SplitCost("gpt-6.3-astra", at, 1_000_000_000_001, 0, 0, 0, 5)),
		"a negative count":        second(SplitCost("gpt-6.3-astra", at, -1, 0, 0, 0, 5)),
		"a negative cost":         second(SplitCost("gpt-6.3-astra", at, 1, 0, 0, 0, -1)),
		"a cost too high":         second(SplitCost("gpt-6.3-astra", at, 1, 0, 0, 0, 1_000_000_000_000_001)),
	} {
		if ok {
			t.Errorf("%s has a split", name)
		}
	}
}

func second(_ Split, ok bool) bool { return ok }

func TestSplitCostPartsAddUpToTheCost(t *testing.T) {
	t.Parallel()
	newYear := time.Date(2027, time.February, 1, 0, 0, 0, 0, time.UTC)
	for name := range prices {
		for _, cost := range []int64{1, 7, 1_000_003, maxSplitCost} {
			s, ok := SplitCost(name, newYear, 1_000_003, 7_000_001, 13_007, 999, cost)
			if sum := s.Input + s.CacheRead + s.CacheWrite + s.Output; !ok || sum != cost {
				t.Errorf("%s: the parts of %d add up to %d, ok %v: %+v", name, cost, sum, ok, s)
			}
		}
	}
}

func TestEstimateRequestPricesTheLongCacheWrite(t *testing.T) {
	at := time.Date(2026, time.December, 25, 12, 0, 0, 0, time.UTC)
	const model = "claude-sonnet-5-6"
	long, ok := EstimateRequest(model, at, 2, 104610, 0, 4733, 280)
	if !ok || long != 32197 {
		t.Errorf("written for 1 hour: %d %v, want 32197", long, ok)
	}
	short, ok := EstimateRequest(model, at, 2, 104610, 4733, 0, 280)
	if !ok || short != 25098 {
		t.Errorf("written for 5 minutes: %d %v, want 25098", short, ok)
	}
	split, ok := SplitCost(model, at, 2, 104610, 4733, 280, long)
	want := Split{Input: 4, CacheRead: 10461, CacheWrite: 18932, Output: 2800, Saved: 189293}
	if !ok || split != want {
		t.Errorf("split %+v %v, want %+v", split, ok, want)
	}
	// A list without a price for the long lifetime counts the short one.
	a, _ := EstimateRequest("gpt-6-sol", at, 0, 0, 1000, 0, 0)
	b, ok := EstimateRequest("gpt-6-sol", at, 0, 0, 0, 1000, 0)
	if !ok || a != b {
		t.Errorf("without a long price: %d and %d", a, b)
	}
	if _, ok := EstimateRequest(model, at, 0, 0, 0, MaxPricedTokens+1, 0); ok {
		t.Error("a count above the cap has a price")
	}
}
