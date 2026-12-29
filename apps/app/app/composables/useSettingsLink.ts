// SPDX-License-Identifier: Elastic-2.0

import { settingsLink } from '#ui/settings'

/** The link to one card of the settings. The page opens its tab and scrolls to it. */
export function useSettingsLink() {
  const localePath = useLocalePath()
  return (card: SettingsCard) =>
    settingsLink({ path: localePath('/settings'), query: {} }, settingsGroup(card), card)
}
