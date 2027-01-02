// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it, vi } from 'vitest'
import { countPublished, dayIn } from '../app/utils/releases-today'

const berlin = { date: '2027-01-01', timeZone: 'Europe/Berlin' }
const page = (published: (string | null)[], next: string | null = null) =>
  ({
    items: published.map((published_at) => ({ published_at })),
    next_cursor: next,
  }) as Schemas['ReleaseList']

describe('dayIn', () => {
  it('uses the time zone of the viewer', () => {
    expect(dayIn('2026-12-31T23:30:00Z', 'Europe/Berlin')).toBe('2027-01-01')
    expect(dayIn('2026-12-31T23:30:00Z', 'America/New_York')).toBe('2026-12-31')
  })
})

describe('countPublished', () => {
  it('counts every release of a project on the day, and only that day', async () => {
    const read = async () =>
      page([
        null,
        '2026-12-31T22:59:59Z',
        '2026-12-31T23:00:00Z',
        '2027-01-01T10:00:00Z',
        '2027-01-01T23:00:00Z',
      ])
    expect(await countPublished(['a'], berlin, read)).toEqual({ count: 2, failed: 0 })
  })

  it('reads every page of every project', async () => {
    const read = vi.fn(async (id: string, cursor: string | null) =>
      id === 'a' && !cursor ? page(['2027-01-01T08:00:00Z'], 'next') : page(['2027-01-01T09:00:00Z']),
    )
    expect(await countPublished(['a', 'b'], berlin, read)).toEqual({ count: 3, failed: 0 })
    expect(read.mock.calls).toEqual(
      expect.arrayContaining([
        ['a', null],
        ['a', 'next'],
        ['b', null],
      ]),
    )
  })

  it('names the projects it could not read, and counts nothing of a half read one', async () => {
    const read = async (id: string, cursor: string | null) => {
      if (id === 'a' && cursor) throw new Error('offline')
      return page(['2027-01-01T08:00:00Z'], id === 'a' ? 'next' : null)
    }
    expect(await countPublished(['a', 'b', 'c'], berlin, read)).toEqual({ count: 2, failed: 1 })
  })

  it('asks at most six projects at the same time', async () => {
    let open = 0
    let most = 0
    const read = async () => {
      most = Math.max(most, ++open)
      await new Promise((resolve) => setTimeout(resolve, 1))
      open--
      return page([])
    }
    await countPublished(
      Array.from({ length: 20 }, (_, n) => String(n)),
      berlin,
      read,
    )
    expect(most).toBe(6)
  })
})
