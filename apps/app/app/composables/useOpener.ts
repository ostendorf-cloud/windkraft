// SPDX-License-Identifier: Elastic-2.0

/**
 * The dialogs of a page have no trigger of their own: this gives the focus back to the button that started
 * the flow, such as the button of a menu, once `dialogOpen` turns false. Call the returned function at
 * every start, so that an earlier button is never used.
 */
export function useOpener(dialogOpen: () => boolean): (button: HTMLElement) => void {
  let opener: HTMLElement | null = null
  watch(dialogOpen, (open) => {
    if (!open) setTimeout(() => opener?.isConnected && opener.focus())
  })
  return (button) => {
    opener = button
  }
}
