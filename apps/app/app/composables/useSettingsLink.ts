// SPDX-License-Identifier: Elastic-2.0

/** The link to one card of the settings. The page opens its tab and scrolls to it. */
export function useSettingsLink() {
  const localePath = useLocalePath()
  return (card: SettingsCard) => ({ path: localePath('/settings'), hash: `#${card}` })
}
