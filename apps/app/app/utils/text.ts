// SPDX-License-Identifier: Elastic-2.0

/** A key of the API such as `changes_requested` as a short phrase: `Changes requested`. */
export function humanizeKey(key: string): string {
  const text = key.replace(/[_-]+/g, ' ').trim()
  return text.charAt(0).toUpperCase() + text.slice(1)
}

/** The id after the one that is selected, else the one before, else `null`. */
export function nextSelection(ids: readonly string[], current: string | null): string | null {
  if (current === null) return null
  const index = ids.indexOf(current)
  if (index === -1) return ids[0] ?? null
  return ids[index + 1] ?? ids[index - 1] ?? null
}

/** The names of the checks that run again, as one line. Empty without a repeat. */
export function repeatingCheckNames(
  task: { repeating_checks?: readonly string[] | null } | undefined,
): string {
  return task?.repeating_checks?.join(', ') ?? ''
}
