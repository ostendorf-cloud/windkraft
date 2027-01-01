// SPDX-License-Identifier: Elastic-2.0

export const settingsInventory = {
  general: ['notifications'],
  work: ['scheduler', 'task-limits', 'suggestions', 'global-decisions', 'opinions'],
  orchestrator: ['orchestrator', 'orchestrator-authority', 'orchestrator-controls'],
  usage: ['budgets', 'usage-review', 'usage-reporters'],
  connections: ['runner-login', 'sources'],
} as const
export type SettingsTab = keyof typeof settingsInventory
export type SettingsCard = (typeof settingsInventory)[keyof typeof settingsInventory][number]

export function settingsGroup(card: SettingsCard) {
  return Object.entries(settingsInventory).find(([, cards]) => cards.some((id) => id === card))![0]
}

export function accountDestination(path: string, hash: string) {
  if (hash === '#api-tokens') return { path, query: { panel: 'api-keys' } }
  if (hash === '#appearance' || hash === '#account') return { path, hash }
}
