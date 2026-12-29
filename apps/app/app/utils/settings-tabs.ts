// SPDX-License-Identifier: Elastic-2.0

export const settingsInventory = {
  general: ['account', 'appearance', 'notifications'],
  work: ['scheduler', 'task-limits', 'suggestions', 'global-decisions', 'opinions'],
  orchestrator: ['orchestrator', 'orchestrator-authority'],
  usage: ['budgets', 'usage-review', 'usage-reporters'],
  connections: ['runner-login', 'sources', 'api-tokens'],
} as const
export type SettingsTab = keyof typeof settingsInventory
export type SettingsCard = (typeof settingsInventory)[keyof typeof settingsInventory][number]

export function settingsGroup(card: SettingsCard) {
  return Object.entries(settingsInventory).find(([, cards]) => cards.some((id) => id === card))![0]
}
