// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/** The releases published on one day, and how many projects could not be read. */
export interface PublishedOnDay {
  count: number
  failed: number
}

/** The calendar day of a moment in a time zone, as `2027-01-31`. */
export function dayIn(at: string | number, timeZone: string): string {
  // The Swedish format is the ISO one.
  return new Intl.DateTimeFormat('sv-SE', {
    timeZone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).format(new Date(at))
}

/** The projects that are read at the same time. */
const parallel = 6

/** Reads every page of the releases of every project. A project that fails does not stop the others. */
export async function countPublished(
  projectIds: readonly string[],
  day: { date: string; timeZone: string },
  read: (projectId: string, cursor: string | null) => Promise<Schemas['ReleaseList']>,
): Promise<PublishedOnDay> {
  const result: PublishedOnDay = { count: 0, failed: 0 }
  const waiting = [...projectIds]
  async function work() {
    for (let id = waiting.shift(); id !== undefined; id = waiting.shift()) {
      try {
        let cursor: string | null = null
        let count = 0
        do {
          const page: Schemas['ReleaseList'] = await read(id, cursor)
          count += page.items.filter(
            (item) => item.published_at && dayIn(item.published_at, day.timeZone) === day.date,
          ).length
          cursor = page.next_cursor
        } while (cursor)
        result.count += count
      } catch {
        result.failed++
      }
    }
  }
  await Promise.all(Array.from({ length: parallel }, work))
  return result
}
