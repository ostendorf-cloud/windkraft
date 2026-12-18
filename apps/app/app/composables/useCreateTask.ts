// SPDX-License-Identifier: Elastic-2.0

/** The dialog "New task" is one for the whole app. A button and a shortcut open it. */
export function useCreateTask() {
  const open = useState('create-task-open', () => false)
  return { open, show: () => (open.value = true) }
}

/** The key that opens the dialog. It is shown next to the button. */
export const createTaskKey = 'c'

/** True while a dialog, a menu or a list of choices is open. The shortcut waits then. */
export function isOverlayOpen(root: ParentNode = document): boolean {
  return (
    root.querySelector(
      '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"], [aria-expanded="true"][aria-haspopup]',
    ) !== null
  )
}

/** True when the key press happens in a field where the person types. */
export function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  return target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName)
}
