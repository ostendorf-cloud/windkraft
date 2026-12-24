// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

// The rules of releases. A release is "next" or a version X.Y.Z. Components show the result.

export const nextRelease = 'next'

const versionPattern = /^(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})$/

/** A version a person typed, without a leading "v". `null` when it is not a version. */
export function parseVersion(value: string): string | null {
  const version = value.trim().replace(/^v/, '')
  return versionPattern.test(version) ? version : null
}

/** A release a person typed: "next" or a version. `null` when it is neither. */
export function parseRelease(value: string): string | null {
  return value.trim() === nextRelease ? nextRelease : parseVersion(value)
}

/** The versions of the releases of a project, as the list orders them. */
export function versionsOf(releases: readonly Schemas['Release'][]): string[] {
  return releases.map((release) => release.release).filter((release) => release !== nextRelease)
}

/** The release a task shows: the version that contains it, else the one it is planned for. */
export function taskRelease(task: Pick<Schemas['TaskSummary'], 'target_release' | 'released_in'>) {
  return task.released_in ?? task.target_release ?? null
}

/** The groups of a release, in the order the views show them. */
export const releaseGroups = ['late', 'running', 'waiting', 'not_started', 'done'] as const
export type ReleaseGroup = (typeof releaseGroups)[number]

export function releaseProgress(counts: Schemas['ReleaseCounts']) {
  const total = counts.done + counts.late + counts.running + counts.waiting + counts.not_started
  return {
    done: counts.done,
    total,
    percent: total === 0 ? 0 : Math.floor((counts.done * 100) / total),
  }
}

/** The segments of the progress bar as start and width in percent. Empty groups have none. */
export function progressSegments(counts: Schemas['ReleaseCounts']) {
  const { total } = releaseProgress(counts)
  const order = ['done', 'late', 'running', 'waiting', 'not_started'] as const
  let start = 0
  return order.flatMap((group) => {
    if (total === 0 || counts[group] === 0) return []
    const width = (counts[group] * 100) / total
    const segment = { group, start, width }
    start += width
    return [segment]
  })
}

/** The most tasks one change of the release takes. */
export const maxReleaseTasks = 200

/** What the page shows of the comparison with the tags. Without the GitHub App it shows no result. */
export function tagCheckView(check: Pick<Schemas['ReleaseTagCheck'], 'available' | 'state'>) {
  if (!check.available) return 'noApp'
  return check.state === 'none' ? 'open' : check.state
}

/** How a task differs: released in the version, or finished and not contained in it. */
export function tagDifference(
  difference: Pick<Schemas['ReleaseTagDifference'], 'released_in' | 'tag_version'>,
) {
  if (difference.released_in === null) return 'notContained'
  return difference.tag_version === null ? 'noTag' : 'otherTag'
}
