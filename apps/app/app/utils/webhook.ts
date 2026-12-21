// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

export type Webhook = Schemas['Webhook']

export const maxWebhookUrl = 2000

/** What the card of the webhook shows. */
export interface WebhookView {
  /** `none`: no webhook yet. `saved`: there is one. */
  state: 'none' | 'saved'
  /** The secret that was just made. It shows once and is not part of any later read. */
  secret: string | null
  /**
   * The latest delivery: `none` while there was none, `waiting` while it was not tried yet, `pending` while
   * a retry is due after an error.
   */
  delivery: 'none' | 'delivered' | 'waiting' | 'pending' | 'failed'
  /** The short error of the latest delivery, such as `status 503`. */
  error: string | null
}

export function webhookView(webhook: Webhook | null | undefined, secret: string | null = null): WebhookView {
  if (!webhook) return { state: 'none', secret, delivery: 'none', error: null }
  const last = webhook.last_delivery
  return {
    state: 'saved',
    secret,
    delivery: last ? (last.status === 'pending' && !last.error ? 'waiting' : last.status) : 'none',
    error: last?.error ?? null,
  }
}

/** The problem with an address before it is sent, or null. The server checks it again. */
export function webhookUrlProblem(url: string): 'required' | 'https' | 'long' | null {
  const value = url.trim()
  if (value === '') return 'required'
  if (!value.startsWith('https://')) return 'https'
  if (value.length > maxWebhookUrl) return 'long'
  return null
}
