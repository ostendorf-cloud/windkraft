// SPDX-License-Identifier: Elastic-2.0

import { expect, it } from 'vitest'
import { settingsGroup, settingsInventory } from '../app/utils/settings-tabs.ts'
import { settingsLink } from '@ostendorf-cloud/ui/app/settings/index.ts'

it('keeps the published group and card addresses in order', () => {
  expect(Object.entries(settingsInventory)).toEqual([
    ['general', ['account', 'appearance', 'notifications']],
    ['work', ['scheduler', 'task-limits', 'suggestions', 'global-decisions', 'opinions']],
    ['orchestrator', ['orchestrator', 'orchestrator-authority']],
    ['usage', ['budgets', 'usage-review', 'usage-reporters']],
    ['connections', ['runner-login', 'sources', 'api-tokens']],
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
