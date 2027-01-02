// SPDX-License-Identifier: Elastic-2.0

/** The other rows in the order in which they take over from `id`: those after it, then those before it. */
export function rowsAround(ids: readonly string[], id: string): string[] {
  const index = ids.indexOf(id)
  if (index < 0) return []
  return [...ids.slice(index + 1), ...ids.slice(0, index).reverse()]
}
