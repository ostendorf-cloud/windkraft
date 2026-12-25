// SPDX-License-Identifier: Elastic-2.0

import { ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { runUsageView } from '../app/utils/run-usage'
import { useFormat } from '../app/composables/useFormat'

const usage = {
  requests: 12,
  costed_requests: 12,
  estimated_requests: 0,
  input_tokens: 12345,
  output_tokens: 3210,
  cache_read_tokens: 90000,
  cache_creation_tokens: 8765,
  cache_share: 0.81,
  cost_usd: 0.42,
  models: ['claude-sonnet-5-5'],
  approximate: true,
}

describe('runUsageView', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('shows nothing for a run without usage', () => {
    expect(runUsageView(null)).toBeNull()
    expect(runUsageView(undefined)).toBeNull()
  })

  it('adds the two cache numbers into one', () => {
    expect(runUsageView(usage)).toMatchObject({
      costUsd: 0.42,
      inputTokens: 12345,
      outputTokens: 3210,
      cacheTokens: 98765,
      cacheReadTokens: 90000,
      cacheCreationTokens: 8765,
      cacheShare: 0.81,
      requests: 12,
      models: ['claude-sonnet-5-5'],
      incomplete: false,
    })
  })

  it('tells that the cost is incomplete when a request carries none', () => {
    expect(runUsageView({ ...usage, costed_requests: 11 })?.incomplete).toBe(true)
    expect(runUsageView({ ...usage, requests: 0, costed_requests: 0 })?.incomplete).toBe(false)
  })

  it('tells how many requests windkraft estimated', () => {
    expect(runUsageView(usage)?.estimatedRequests).toBe(0)
    expect(runUsageView({ ...usage, estimated_requests: 3 })?.estimatedRequests).toBe(3)
  })

  it('formats the cost with the locale and keeps a small amount visible', () => {
    vi.stubGlobal('useI18n', () => ({ locale: ref('en-US') }))
    expect(useFormat().cost(0.42)).toBe('$0.42')
    expect(useFormat().cost(0.0042)).toBe('$0.0042')
    expect(useFormat().cost(0)).toBe('$0.00')
    vi.stubGlobal('useI18n', () => ({ locale: ref('de-DE') }))
    expect(useFormat().cost(1234.5)).toMatch(/^1\.234,50\s\$$/)
  })
})
