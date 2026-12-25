// SPDX-License-Identifier: Elastic-2.0

package provider

import "time"

// A Price is what a provider asks for the tokens of a model from a date on: the
// standard tier and, where the price grows with the size of a request, the price
// of a short request. The amounts are US dollars per billion tokens, so $0.075
// per million tokens is 75.
type Price struct {
	// From is the UTC date the price counts from, zero for the first one.
	From   time.Time
	Input  int64
	Output int64
	// CacheRead is the price of a token read from the cache.
	CacheRead int64
	// CacheWrite is the price of a token written to the cache for the shortest
	// lifetime. Zero means the provider lists none: a written token then counts
	// at the input price.
	CacheWrite int64
	// Source is the page of the provider that lists the price, read on Read.
	Source string
	Read   time.Time
}

// The price pages of the providers.
const (
	openAIPrices    = "https://developers.openai.com/api/docs/pricing"
	googlePrices    = "https://ai.google.dev/gemini-api/docs/pricing"
	anthropicPrices = "https://platform.claude.com/docs/en/about-claude/pricing"
)

// prices lists the prices of each model, oldest first. A price change adds an
// entry with a new From. It never rewrites an old one: the runs before the date
// keep their price. The migration that estimated the cost of the runs before
// this list existed holds its own copy and never reads this one.
//
// Left out on purpose:
//   - OpenAI charges more for a request above 272,000 input tokens, Google for
//     gemini-3.1-pro-preview above 200,000, Anthropic for claude-haiku-5-5 above
//     100,000. A run reports one total, which does not show the size of a request.
//   - Google announces prices for cache writes of the Gemini 4 models from
//     2027-01-12. Antigravity reports no cache writes. The storage fee per hour
//     is left out too: no run reports a duration of its cache.
var prices = buildPrices()

// unpriced gives each model of the table above that has no price the reason.
var unpriced = buildUnpriced()

func buildPrices() map[string][]Price {
	m := map[string][]Price{}
	read := time.Date(2026, time.December, 25, 0, 0, 0, 0, time.UTC)
	add := func(source string, from time.Time, input, cacheRead, cacheWrite, output int64, names ...string) {
		for _, n := range names {
			m[n] = append(m[n], Price{
				From: from, Input: input, CacheRead: cacheRead, CacheWrite: cacheWrite, Output: output,
				Source: source, Read: read,
			})
		}
	}
	first := time.Time{}

	// OpenAI: the cache write price is the one for 30 minutes.
	add(openAIPrices, first, 8000, 400, 10000, 40000, "gpt-6.3-astra", "gpt-6.2-astra")
	add(openAIPrices, first, 10000, 1000, 12500, 50000, "gpt-6-astra")
	add(openAIPrices, first, 2000, 100, 2500, 10000, "gpt-6.2-sol", "gpt-6.1-sol")
	add(openAIPrices, first, 2000, 200, 2500, 10000, "gpt-6-sol")
	add(openAIPrices, first, 1000, 50, 1250, 5000, "gpt-6.1-terra")
	add(openAIPrices, first, 100, 10, 125, 500, "gpt-6-luna")
	add(openAIPrices, first, 5000, 500, 6250, 30000, "gpt-5.6-sol")
	add(openAIPrices, first, 2000, 200, 2500, 12000, "gpt-5.6-terra")
	add(openAIPrices, first, 200, 20, 250, 1200, "gpt-5.6-luna")
	add(openAIPrices, first, 5000, 500, 0, 30000, "gpt-5.5")

	// Google: the output price includes the thinking tokens.
	efforts := []string{"low", "medium", "high", "xhigh"}
	gemini4 := func(name string, input, cacheRead, output int64) {
		base := "gemini-4-" + name
		add(googlePrices, first, input, cacheRead, 0, output, base)
		for _, effort := range efforts {
			add(googlePrices, first, input, cacheRead, 0, output, base+"-"+effort)
		}
	}
	gemini4("carbon", 4000, 200, 20000)
	gemini4("neon", 3000, 150, 15000)
	gemini4("hydrogen", 1500, 75, 7500)
	newYear := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, v := range []string{"3.6", "3.8"} {
		for _, effort := range []string{"low", "high"} {
			name := "gemini-" + v + "-flash-" + effort
			add(googlePrices, first, 750, 75, 0, 3750, name)
			add(googlePrices, newYear, 1500, 150, 0, 7500, name)
		}
	}
	add(googlePrices, first, 300, 30, 0, 2500, "gemini-3.5-flash-lite")
	add(googlePrices, first, 2000, 200, 0, 12000, "gemini-3.1-pro-preview", "gemini-3.1-pro-low")
	add(googlePrices, first, 250, 25, 0, 1500, "gemini-3.1-flash-lite")
	add(googlePrices, first, 500, 50, 0, 3000, "gemini-3-flash-preview")

	// Anthropic: the cache write price is the one for 5 minutes. Antigravity
	// offers the models with an effort suffix.
	claude := func(input, cacheRead, cacheWrite, output int64, bases ...string) {
		for _, base := range bases {
			add(anthropicPrices, first, input, cacheRead, cacheWrite, output, base)
		}
	}
	claude(4000, 200, 5000, 20000, "claude-opus-5-5", "claude-opus-5-6")
	claude(2000, 100, 2500, 10000, "claude-sonnet-5-5", "claude-sonnet-5-6")
	claude(100, 10, 125, 500, "claude-haiku-5-5")
	claude(8000, 200, 10000, 40000, "claude-fable-5-2")
	for _, effort := range []string{"low", "medium", "high", "max"} {
		claude(4000, 200, 5000, 20000, "claude-opus-5-5-"+effort)
		claude(2000, 100, 2500, 10000, "claude-sonnet-5-5-"+effort)
	}
	return m
}

func buildUnpriced() map[string]string {
	m := map[string]string{}
	add := func(reason string, names ...string) {
		for _, n := range names {
			m[n] = reason
		}
	}
	const notListed = "the provider page lists no price"
	add(notListed, "gemini-4-argon", "gemini-3.1-flash-lite-preview", "gemini-3-pro-preview")
	for _, effort := range []string{"low", "medium", "high", "xhigh"} {
		add(notListed, "gemini-4-argon-"+effort)
	}
	for _, v := range []string{"3.5", "3.7"} {
		add(notListed, "gemini-"+v+"-flash-low", "gemini-"+v+"-flash-high")
	}
	add("an alias: Claude Code reports the model and the cost itself", "fable", "opus", "sonnet", "haiku")
	return m
}

// maxPricedTokens is the most tokens of one kind EstimateCost takes, so the sum
// cannot overflow.
const maxPricedTokens = 1_000_000_000_000

// EstimateCost returns what the tokens of a request cost at list price, in
// millionths of a US dollar, rounded half up. The price is the one that counted
// at the time of the request. The name of the model is read as FamilyOfModel
// reads it. ok is false for a model without a price and for a count below zero or
// above 10^12.
func EstimateCost(model string, at time.Time, input, cacheRead, cacheWrite, output int64) (micros int64, ok bool) {
	for _, n := range []int64{input, cacheRead, cacheWrite, output} {
		if n < 0 || n > maxPricedTokens {
			return 0, false
		}
	}
	var price *Price
	entries := prices[normalizeModel(model)]
	for i := range entries {
		if !entries[i].From.After(at) {
			price = &entries[i]
		}
	}
	if price == nil {
		return 0, false
	}
	writePrice := price.CacheWrite
	if writePrice == 0 {
		writePrice = price.Input
	}
	sum := input*price.Input + cacheRead*price.CacheRead + cacheWrite*writePrice + output*price.Output
	return (sum + 500) / 1000, true
}

// PriceDates returns for each model with a price the dates its prices count
// from, oldest first. The zero time is the first one.
func PriceDates() map[string][]time.Time {
	out := make(map[string][]time.Time, len(prices))
	for name, entries := range prices {
		for _, p := range entries {
			out[name] = append(out[name], p.From)
		}
	}
	return out
}
