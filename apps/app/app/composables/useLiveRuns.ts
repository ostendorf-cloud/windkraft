// SPDX-License-Identifier: Elastic-2.0

/**
 * The live runs of every runner, from all pages: a card counts its slots in use from them. `null` while pages
 * are missing or the read failed, as a count of a part would be wrong.
 */
export function useLiveRuns() {
  const sessions = useSessionListQuery({ running: true }, { all: true })
  const byRunner = computed(() =>
    sessions.query.data.value && !sessions.query.hasNextPage.value && sessions.query.status.value !== 'error'
      ? runsByRunner(sessions.items.value)
      : null,
  )
  return {
    byRunner,
    /** The live runs of one runner, an empty list when it has none. */
    of: (runnerId: string): LiveRun[] | null =>
      byRunner.value ? (byRunner.value.get(runnerId) ?? []) : null,
  }
}
