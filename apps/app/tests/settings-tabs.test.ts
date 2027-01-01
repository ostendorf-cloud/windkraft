// SPDX-License-Identifier: Elastic-2.0

import { expect, it } from 'vitest'
import { accountDestination, settingsGroup, settingsInventory } from '../app/utils/settings-tabs.ts'
import { settingsLink } from '@ostendorf-cloud/ui/app/settings/index.ts'

it('keeps the published group and card addresses in order', () => {
  expect(Object.entries(settingsInventory)).toEqual([
    ['general', ['notifications']],
    ['work', ['scheduler', 'task-limits', 'suggestions', 'global-decisions', 'opinions']],
    ['orchestrator', ['orchestrator', 'orchestrator-authority', 'orchestrator-controls']],
    ['usage', ['budgets', 'usage-review', 'usage-reporters']],
    ['connections', ['runner-login', 'sources']],
  ])
})

it.each(['/en-US/settings', '/de-DE/settings'])('links each card to its group at %s', (path) => {
  for (const [tab, cards] of Object.entries(settingsInventory)) {
    for (const card of cards) {
      expect(settingsLink({ path, query: {} }, settingsGroup(card), card)).toEqual({
        path,
        query: { tab },
        hash: `#${card}`,
      })
    }
  }
})

it.each(['/en-US/account', '/de-DE/account'])('keeps personal links in the current locale at %s', (path) => {
  expect(accountDestination(path, '#api-tokens')).toEqual({ path, query: { panel: 'api-keys' } })
  for (const hash of ['#account', '#appearance'])
    expect(accountDestination(path, hash)).toEqual({ path, hash })
  expect(accountDestination(path, '#notifications')).toBeUndefined()
})
