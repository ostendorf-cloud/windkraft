// SPDX-License-Identifier: Elastic-2.0
import { rowsAround } from '../utils/row-focus'

// A held key repeats: it must not run the action of the next row, which the person has not read yet.
function ignoreRepeat(event: KeyboardEvent) {
  if (!event.repeat || event.key !== 'Enter') return
  event.preventDefault()
  event.stopImmediatePropagation()
}

/**
 * Keeps the place of a person in a list whose action removes the row. When the removal is rendered, the focus
 * goes to the control of the next row that is left, then of the previous one, otherwise to the page heading.
 * The list can change before or after the answer of the request, so the removal counts, not the answer.
 *
 * Call the returned function before the request, with the row, or `null` when the action clears the list. It
 * returns a function that drops the transfer: call it when the request fails.
 */
export function useRowFocus(ids: () => readonly string[], controlOf: (id: string) => HTMLElement | null) {
  let transfer: { control: HTMLElement; around: string[] } | null = null

  // Runs before the rows are patched: a removed control has lost the focus already.
  watch(ids, async () => {
    const current = transfer
    if (!current) return
    const owned = document.activeElement === current.control
    await nextTick()
    if (transfer !== current || current.control.isConnected) return
    transfer = null
    if (!owned) return
    const left = new Set(ids())
    const next = current.around.find((id) => left.has(id))
    const target =
      (next === undefined ? null : controlOf(next)) ?? document.querySelector<HTMLElement>('main h1')
    target?.addEventListener('keydown', ignoreRepeat, true)
    target?.focus()
  })
  onScopeDispose(() => (transfer = null))

  return (id: string | null, control: HTMLElement) => {
    const mine = { control, around: id === null ? [] : rowsAround(ids(), id) }
    transfer = mine
    return () => {
      if (transfer === mine) transfer = null
    }
  }
}
