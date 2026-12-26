// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { settingsCard, settingsCards, settingsTab, settingsTabs } from '../app/utils/settings-tabs.ts'

describe('the tabs of the settings', () => {
  it.each(Object.entries(settingsCards))('open the tab of #%s', (card, tab) => {
    expect(settingsCard(`#${card}`)).toBe(card)
    expect(settingsTab(null, `#${card}`)).toBe(tab)
  })

  it('have a card each', () => {
    expect(new Set(Object.values(settingsCards))).toEqual(new Set(settingsTabs))
  })

  it('let the anchor win over the parameter', () => {
    expect(settingsTab('work', '#budgets')).toBe('usage')
  })

  it('take the parameter without a card', () => {
    expect(settingsTab('usage', '')).toBe('usage')
    expect(settingsTab('usage', '#nope')).toBe('usage')
  })

  it.each([
    [null, ''],
    ['nope', ''],
    [null, '#nope'],
    ['constructor', '#constructor'],
  ])('show General for the parameter %s and the hash "%s"', (tab, hash) => {
    expect(settingsTab(tab, hash)).toBe('general')
    expect(settingsCard(hash)).toBeNull()
  })
})
