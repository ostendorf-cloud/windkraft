// SPDX-License-Identifier: Elastic-2.0

/**
 * Keeps track of changes that show before the server answers. Several changes of one object can be
 * on their way. The value before the first one is what a failure goes back to, and only the latest
 * change decides: an older one that fails leaves the newer one alone.
 */
export function createOptimisticTracker<T>() {
  const state = new Map<string, { original: T; latest: number; pending: number }>()
  let counter = 0

  return {
    /** A change starts. `current` is the value shown now. Returns the number of this change. */
    begin(id: string, current: T): number {
      let entry = state.get(id)
      if (!entry) {
        entry = { original: current, latest: 0, pending: 0 }
        state.set(id, entry)
      }
      entry.pending += 1
      counter += 1
      entry.latest = counter
      return counter
    },
    /** A change failed. Returns the value to go back to, or `null` when a newer change is on its way. */
    fail(id: string, change: number): T | null {
      const entry = state.get(id)
      return entry && entry.latest === change ? entry.original : null
    },
    /** A change ended, with or without success. */
    settle(id: string): void {
      const entry = state.get(id)
      if (!entry) return
      entry.pending -= 1
      if (entry.pending <= 0) state.delete(id)
    },
  }
}
