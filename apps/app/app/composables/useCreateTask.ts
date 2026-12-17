/** The dialog "New task" is one for the whole app. A button and a shortcut open it. */
export function useCreateTask() {
  const open = useState('create-task-open', () => false)
  return { open, show: () => (open.value = true) }
}

/** The key that opens the dialog. It is shown next to the button. */
export const createTaskKey = 'c'

/** True when the key press happens in a field where the person types. */
export function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  return target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName)
}
