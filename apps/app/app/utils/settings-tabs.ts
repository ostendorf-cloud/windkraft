// SPDX-License-Identifier: Elastic-2.0

export const settingsTabs = ['general', 'work', 'orchestrator', 'usage', 'connections'] as const
export type SettingsTab = (typeof settingsTabs)[number]

/** The tab of each anchor on the page. */
export const settingsCards = {
  account: 'general',
  appearance: 'general',
  notifications: 'general',
  scheduler: 'work',
  'task-limits': 'work',
  suggestions: 'work',
  'global-decisions': 'work',
  opinions: 'work',
  orchestrator: 'orchestrator',
  'orchestrator-authority': 'orchestrator',
  budgets: 'usage',
  'usage-review': 'usage',
  'usage-reporters': 'usage',
  'runner-login': 'connections',
  sources: 'connections',
  'api-tokens': 'connections',
} as const satisfies Record<string, SettingsTab>
export type SettingsCard = keyof typeof settingsCards

/** The card that `#name` names, or `null`. */
export function settingsCard(hash: string): SettingsCard | null {
  const name = hash.slice(1)
  return Object.hasOwn(settingsCards, name) ? (name as SettingsCard) : null
}

/** The open tab: the one of the card in the hash, else the parameter `tab`, else General. */
export function settingsTab(tab: string | null, hash: string): SettingsTab {
  const card = settingsCard(hash)
  if (card) return settingsCards[card]
  return settingsTabs.find((value) => value === tab) ?? 'general'
}
