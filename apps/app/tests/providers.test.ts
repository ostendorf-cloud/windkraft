// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import {
  accountsByProvider,
  belowReserve,
  limitCounts,
  limitWindow,
  pausedUntil,
  providerStatuses,
  shortTokens,
  tightestLimit,
  worstStatus,
} from '../app/utils/providers'

const now = Date.parse('2026-12-21T12:00:00Z')
const later = '2026-12-21T14:00:00Z'

const limit = (over: Partial<Schemas['ProviderLimit']> = {}): Schemas['ProviderLimit'] => ({
  window: 'five_hour',
  left_percent: 62,
  resets_at: later,
  observed_at: '2026-12-21T11:59:00Z',
  unavailable: null,
  ...over,
})
const unreadable = (reason: Schemas['ProviderLimitUnavailable']) =>
  limit({ left_percent: null, resets_at: null, unavailable: reason })

const account = (over: Partial<Schemas['ProviderAccount']> = {}): Schemas['ProviderAccount'] => ({
  name: 'a',
  family: 'anthropic',
  provider: 'claude',
  billing: 'subscription',
  reserve_percent: 20,
  public_projects: true,
  limits: [limit()],
  usage: { today_tokens: 0, week_tokens: 0 },
  runners: [],
  paused_until: null,
  blocked_by: null,
  ...over,
})

describe('tightestLimit', () => {
  it('takes the limit with the least left', () => {
    const tight = limit({ window: 'week', left_percent: 41 })
    expect(tightestLimit([limit(), tight], 'claude', now)?.limit).toBe(tight)
  })

  it('takes the only limit of an account with just a weekly window', () => {
    const week = limit({ window: 'week', left_percent: 59 })
    expect(tightestLimit([week], 'claude', now)?.limit).toBe(week)
  })

  it('skips a limit without a value and one that reset since', () => {
    expect(
      tightestLimit(
        [unreadable('not_reported'), limit({ left_percent: 3, resets_at: '2026-12-21T11:00:00Z' })],
        'claude',
        now,
      ),
    ).toBeNull()
    expect(limitCounts(limit({ resets_at: null }), now)).toBe(true)
  })
})

describe('providerStatuses', () => {
  it('shows only providers that have an account, with the tightest limit across accounts', () => {
    const items = providerStatuses(
      [
        account({ name: 'a' }),
        account({
          name: 'b',
          limits: [limit({ left_percent: 30 }), limit({ window: 'week', left_percent: 80 })],
        }),
        account({ name: 'c', provider: 'codex', family: 'openai', limits: [limit({ left_percent: 90 })] }),
      ],
      now,
    )
    expect(items.map((item) => [item.provider, item.kind, item.leftPercent])).toEqual([
      ['claude', 'limit', 30],
      ['codex', 'limit', 90],
    ])
    expect(items[0]?.until).toBe(later)
  })

  it('shows an account with only a weekly limit by that limit, not as unavailable', () => {
    const [item] = providerStatuses([account({ limits: [limit({ window: 'week', left_percent: 59 })] })], now)
    expect(item).toMatchObject({ kind: 'limit', leftPercent: 59, reason: null })
  })

  it('picks the lower value when one account has only a weekly limit', () => {
    const [item] = providerStatuses(
      [
        account({
          name: 'a',
          limits: [limit({ left_percent: 62 }), limit({ window: 'week', left_percent: 90 })],
        }),
        account({ name: 'b', limits: [limit({ window: 'week', left_percent: 41 })] }),
      ],
      now,
    )
    expect(item).toMatchObject({ kind: 'limit', leftPercent: 41 })
  })

  it('shows a paused account as paused with its time', () => {
    const [item] = providerStatuses([account({ paused_until: '2026-12-21T14:00:00Z' })], now)
    expect(item).toMatchObject({ kind: 'paused', until: '2026-12-21T14:00:00Z', leftPercent: null })
  })

  it('ignores a paused account while another one can still work', () => {
    const [item] = providerStatuses(
      [
        account({ name: 'a', paused_until: later, limits: [limit({ left_percent: 5 })] }),
        account({ name: 'b', limits: [limit({ left_percent: 70 })] }),
      ],
      now,
    )
    expect(item).toMatchObject({ kind: 'limit', leftPercent: 70 })
  })

  it('says n/a with the reason when no limit can be read', () => {
    const [item] = providerStatuses([account({ limits: [unreadable('program_has_no_reading')] })], now)
    expect(item).toMatchObject({ kind: 'unavailable', reason: 'program_has_no_reading', leftPercent: null })
  })

  it('has no item without accounts', () => {
    expect(providerStatuses([], now)).toEqual([])
    expect(providerStatuses(undefined, now)).toEqual([])
  })
})

describe('the order of the shown limit', () => {
  const day = 24 * 60 * 60 * 1000
  const week = (left: number, resetsIn = 3.5 * day) =>
    limit({ window: 'week', left_percent: left, resets_at: new Date(now + resetsIn).toISOString() })
  // Half of the week is over: 40 percent left runs out long before the reset, 50 lasts.
  const red = week(40)
  // The reset is 2 days ahead, so 5 of 7 days passed: 27 percent left runs out less than a day before it.
  const yellow = week(27, 2 * day)
  // Without a reset time there is no color.
  const plain = limit({ left_percent: 30, resets_at: null })
  const shown = (...limits: Schemas['ProviderLimit'][]) => tightestLimit(limits, 'claude', now)

  it('shows a red limit before an uncolored one with less left', () => {
    expect(shown(plain, red)).toMatchObject({ limit: red, pace: 'early' })
    const [item] = providerStatuses(
      [account({ name: 'a', limits: [plain] }), account({ name: 'b', limits: [red] })],
      now,
    )
    expect(item).toMatchObject({ leftPercent: 40, shown: { account: { name: 'b' }, pace: 'early' } })
  })

  it('shows red before yellow, and yellow before no color', () => {
    expect(shown(yellow, red)?.limit).toBe(red)
    expect(shown(week(5, 6.9 * day), yellow)?.limit).toBe(yellow)
  })

  it('takes the lowest rest within one color, and the first of two equal ones', () => {
    const redder = week(20)
    expect(shown(red, redder)?.limit).toBe(redder)
    const same = week(40)
    expect(shown(red, same)?.limit).toBe(red)
  })

  it('does not count a red limit of a paused account', () => {
    const [item] = providerStatuses(
      [account({ name: 'a', paused_until: later, limits: [red] }), account({ name: 'b', limits: [plain] })],
      now,
    )
    expect(item).toMatchObject({ leftPercent: 30, shown: { pace: null } })
  })
})

describe('small helpers', () => {
  it('ends a pause in the past', () => {
    expect(pausedUntil({ paused_until: '2026-12-21T11:00:00Z' }, now)).toBeNull()
    expect(pausedUntil({ paused_until: later }, now)).toBe(later)
  })

  it('marks a limit at or below the reserve', () => {
    expect(belowReserve(limit({ left_percent: 20 }), { reserve_percent: 20 })).toBe(true)
    expect(belowReserve(limit({ left_percent: 21 }), { reserve_percent: 20 })).toBe(false)
    expect(belowReserve(unreadable('read_failed'), { reserve_percent: 20 })).toBe(false)
  })

  it('names a window', () => {
    expect(limitWindow('five_hour')).toEqual({ key: 'five_hour', model: '' })
    expect(limitWindow('model:opus')).toEqual({ key: 'model', model: 'opus' })
  })

  it('groups accounts by program in a fixed order, with empty programs', () => {
    const groups = accountsByProvider([account({ provider: 'codex' })])
    expect(groups.map((group) => [group.provider, group.accounts.length])).toEqual([
      ['claude', 0],
      ['codex', 1],
      ['antigravity', 0],
      ['opencode', 0],
    ])
  })

  it('shortens tokens', () => {
    expect(shortTokens(1_234_000)).toEqual({ unit: 'm', amount: 1.2 })
    expect(shortTokens(34_000)).toEqual({ unit: 'k', amount: 34 })
    expect(shortTokens(800)).toEqual({ unit: '', amount: 800 })
  })
})

describe('worstStatus', () => {
  // A week limit with `left` percent whose reset is `resetsIn` hours ahead decides the color.
  const week = (left: number, resetsIn: number) =>
    limit({
      window: 'week',
      left_percent: left,
      resets_at: new Date(now + resetsIn * 3_600_000).toISOString(),
      observed_at: new Date(now).toISOString(),
    })
  const red = week(40, 84)
  const yellow = week(27, 48)
  const worst = (...limits: Schemas['ProviderLimit'][]) => {
    const providers = ['claude', 'codex', 'antigravity', 'opencode'] as const
    const accounts = limits.map((own, index) => account({ provider: providers[index]!, limits: [own] }))
    return worstStatus(providerStatuses(accounts, now))?.provider
  }

  it('puts a pause before a red limit', () => {
    const statuses = providerStatuses(
      [account({ limits: [red] }), account({ provider: 'codex', paused_until: later })],
      now,
    )
    expect(worstStatus(statuses)?.kind).toBe('paused')
  })

  it('puts red before yellow before no color, then the least left', () => {
    expect(worst(week(90, 84), yellow, red)).toBe('antigravity')
    expect(worst(week(10, 1), yellow)).toBe('codex')
    expect(worst(week(90, 84), week(80, 84))).toBe('codex')
  })

  it('keeps the first of two equal ones', () => {
    expect(worst(week(90, 84), week(90, 84))).toBe('claude')
  })

  it('has none for unreadable limits alone and for an empty list', () => {
    expect(worst(unreadable('not_reported'))).toBeUndefined()
    expect(worstStatus([])).toBeNull()
  })
})
