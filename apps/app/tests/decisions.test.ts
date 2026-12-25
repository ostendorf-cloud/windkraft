// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  decisionNumber,
  formatDay,
  repositoryName,
  statusesFromParam,
  statusParam,
} from '../app/utils/decisions'

describe('decisionNumber', () => {
  it('has four digits', () => {
    expect(decisionNumber(7)).toBe('0007')
    expect(decisionNumber(1234)).toBe('1234')
  })
})

describe('the status filter', () => {
  it('reads the words of the address in the order of the statuses, without unknown ones', () => {
    expect(statusesFromParam('retired,unknown,accepted,accepted')).toEqual(['accepted', 'retired'])
    expect(statusesFromParam(null)).toEqual([])
  })

  it('adds and removes one status, and an empty choice leaves the address', () => {
    expect(statusParam(['retired'], 'accepted', true)).toBe('accepted,retired')
    expect(statusParam(['accepted', 'retired'], 'retired', false)).toBe('accepted')
    expect(statusParam(['accepted'], 'accepted', false)).toBeNull()
  })
})

describe('repositoryName', () => {
  it('is owner and name for both forms of a GitHub address', () => {
    expect(repositoryName('git@github.com:example/shop.api.git')).toBe('example/shop.api')
    expect(repositoryName('https://github.com/example/shop')).toBe('example/shop')
    expect(repositoryName('file:///srv/shop')).toBe('file:///srv/shop')
  })
})

describe('formatDay', () => {
  it('keeps the day in every time zone', () => {
    expect(formatDay('2026-03-02', 'en-US')).toBe('03/02/2026')
    expect(formatDay('2026-03-02', 'de-DE')).toBe('02.03.2026')
  })

  it('leaves a text that is no day', () => {
    expect(formatDay('soon', 'en-US')).toBe('soon')
  })
})
