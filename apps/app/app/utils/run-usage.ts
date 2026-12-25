// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/**
 * What the app shows of the usage of a run. The numbers are the ones of the server. The cost is an estimate
 * (`approximate` is always true), so the text says "approx." in front of it.
 */
export interface RunUsageView {
  costUsd: number
  inputTokens: number
  outputTokens: number
  /** The tokens read from and written to the cache together. */
  cacheTokens: number
  cacheReadTokens: number
  cacheCreationTokens: number
  /** The share of the input that came from the cache, 0 to 1, `null` without input. */
  cacheShare: number | null
  requests: number
  costedRequests: number
  /** The costed requests whose cost windkraft estimated, because the agent reported none. */
  estimatedRequests: number
  models: string[]
  /** True when some requests carry no cost, so the sum is too low. */
  incomplete: boolean
}

/** The view of a run's usage, or `null` when the run has none. Nothing shows for `null`. */
export function runUsageView(usage: Schemas['RunUsage'] | null | undefined): RunUsageView | null {
  if (!usage) return null
  return {
    costUsd: usage.cost_usd,
    inputTokens: usage.input_tokens,
    outputTokens: usage.output_tokens,
    cacheTokens: usage.cache_read_tokens + usage.cache_creation_tokens,
    cacheReadTokens: usage.cache_read_tokens,
    cacheCreationTokens: usage.cache_creation_tokens,
    cacheShare: usage.cache_share,
    requests: usage.requests,
    costedRequests: usage.costed_requests,
    estimatedRequests: usage.estimated_requests,
    models: usage.models,
    incomplete: usage.costed_requests < usage.requests,
  }
}
