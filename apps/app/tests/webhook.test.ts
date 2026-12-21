// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { webhookUrlProblem, webhookView, type Webhook } from '../app/utils/webhook'

const saved: Webhook = {
  url: 'https://hooks.example.com/windkraft',
  enabled: true,
  created_at: '2026-12-21T12:00:00Z',
  last_delivery: null,
}

describe('webhookView', () => {
  it('has no webhook yet', () => {
    expect(webhookView(null)).toEqual({ state: 'none', secret: null, delivery: 'none', error: null })
    expect(webhookView(undefined).state).toBe('none')
  })

  it('shows a saved webhook without a delivery', () => {
    expect(webhookView(saved)).toEqual({ state: 'saved', secret: null, delivery: 'none', error: null })
  })

  it('shows the secret that was just made, and only that', () => {
    expect(webhookView(saved, 's3cret').secret).toBe('s3cret')
    expect(webhookView(saved).secret).toBeNull()
    expect(webhookView(null, 's3cret').state).toBe('none')
  })

  it('shows a delivery that failed with its short error', () => {
    const failed = { status: 'failed' as const, at: '2026-12-21T12:05:00Z', error: 'status 503' }
    expect(webhookView({ ...saved, last_delivery: failed })).toMatchObject({
      delivery: 'failed',
      error: 'status 503',
    })
    expect(webhookView({ ...saved, last_delivery: { ...failed, status: 'pending' } }).delivery).toBe(
      'pending',
    )
  })

  it('shows a delivery that was not tried yet as waiting, not as failed', () => {
    const view = webhookView({
      ...saved,
      last_delivery: { status: 'pending', at: '2026-12-21T12:05:00Z', error: null },
    })
    expect(view).toMatchObject({ delivery: 'waiting', error: null })
  })

  it('shows a delivery that arrived', () => {
    const view = webhookView({
      ...saved,
      last_delivery: { status: 'delivered', at: '2026-12-21T12:05:00Z', error: null },
    })
    expect(view).toMatchObject({ delivery: 'delivered', error: null })
  })
})

describe('webhookUrlProblem', () => {
  it.each([
    ['', 'required'],
    ['   ', 'required'],
    ['http://example.com', 'https'],
    ['example.com', 'https'],
    [`https://example.com/${'a'.repeat(2000)}`, 'long'],
    ['https://example.com/hook', null],
  ])('%j gives %j', (url, problem) => {
    expect(webhookUrlProblem(url)).toBe(problem)
  })
})
