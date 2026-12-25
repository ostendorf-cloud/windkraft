// SPDX-License-Identifier: Elastic-2.0

// The releases of the mock API, built from its tasks. The rules are those of the server, short: a
// release holds its tasks, and publishing gives the finished ones their version.
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']
type Task = Schemas['Task']

const group = (t: Task, published: boolean, release: string): keyof Schemas['ReleaseCounts'] => {
  if (published && t.released_in === release) return 'done'
  if (t.state === 'done') return published ? 'late' : 'done'
  if (t.step_status === 'running' || t.step_status === 'checking') return 'running'
  return t.state === 'backlog' || t.state === 'new' ? 'not_started' : 'waiting'
}

// The release holds the task: it is its real version, or its target while the task has none or the
// release is not published.
export const inRelease = (t: Task, published: Map<string, string>, release: string): boolean =>
  t.released_in === release || (t.target_release === release && (!t.released_in || !published.has(release)))

export const noTagCheck = (available = true): Schemas['ReleaseTagCheck'] => ({
  available,
  state: 'none',
  reason: null,
  checked_at: null,
  counts: { matching: 0, different: 0, not_checked: 0 },
  differences: [],
  not_checked: [],
})

/** A check that `/__mock/tag-check?kind=` puts on the published releases, about the first tasks. */
export function tagCheck(kind: string, tasks: Task[]): Schemas['ReleaseTagCheck'] {
  if (kind === 'no-app') return noTagCheck(false)
  if (kind === 'failed') return { ...noTagCheck(), state: 'failed', reason: 'no_permission' }
  if (kind !== 'done') return noTagCheck()
  const [first, second] = tasks
  const row = (t: Task | undefined) => ({ task_id: t!.id, number: t!.number, title: t!.title })
  return {
    ...noTagCheck(),
    state: 'done',
    checked_at: new Date().toISOString(),
    counts: { matching: 3, different: 1, not_checked: 1 },
    differences: [{ ...row(first), title: 'x'.repeat(200), released_in: '0.9.0', tag_version: '0.9.1' }],
    not_checked: [{ ...row(second), reason: 'no_pull_request' }],
  }
}

export function releaseDetail(
  tasks: Task[],
  published: Map<string, string>,
  release: string,
  summary: (t: Task) => Schemas['TaskSummary'],
  check: Schemas['ReleaseTagCheck'] = noTagCheck(),
): Schemas['ReleaseDetail'] {
  const at = published.get(release) ?? null
  const groups: Schemas['ReleaseGroups'] = { done: [], late: [], running: [], waiting: [], not_started: [] }
  for (const t of tasks) {
    if (t.state === 'canceled') continue
    if (inRelease(t, published, release)) groups[group(t, at !== null, release)].push(summary(t))
  }
  const counts = {
    done: groups.done.length,
    late: groups.late.length,
    running: groups.running.length,
    waiting: groups.waiting.length,
    not_started: groups.not_started.length,
  }
  return {
    release,
    published_at: at,
    counts,
    groups,
    moved_out: [],
    tag_check: at ? check : noTagCheck(check.available),
  }
}

export function releaseList(
  tasks: Task[],
  published: Map<string, string>,
  summary: (t: Task) => Schemas['TaskSummary'],
): Schemas['ReleaseList'] {
  const names = new Set<string>(published.keys())
  for (const t of tasks) {
    if (t.target_release) names.add(t.target_release)
    if (t.released_in) names.add(t.released_in)
  }
  const order = (a: string, b: string) =>
    a === 'next' ? -1 : b === 'next' ? 1 : b.localeCompare(a, undefined, { numeric: true })
  const items = [...names].sort(order).map((name) => {
    const {
      groups: _groups,
      moved_out: _movedOut,
      tag_check: _check,
      ...release
    } = releaseDetail(tasks, published, name, summary)
    return release
  })
  return { items, next_cursor: null }
}

/** The list of all projects, for the one project of this mock that has tasks. */
export function allReleaseList(
  tasks: Task[],
  published: Map<string, string>,
  project: { id: string; name: string },
  summary: (t: Task) => Schemas['TaskSummary'],
): Schemas['ProjectReleaseList'] {
  const { items } = releaseList(tasks, published, summary)
  const latest = items.find((r) => r.published_at)
  const kept = items
    .filter(
      (r) =>
        !r.published_at ||
        r === latest ||
        r.counts.late + r.counts.running + r.counts.waiting + r.counts.not_started > 0,
    )
    .sort((a, b) =>
      a.published_at && b.published_at
        ? b.published_at.localeCompare(a.published_at)
        : Number(Boolean(a.published_at)) - Number(Boolean(b.published_at)),
    )
  return {
    items: kept.map((r) => ({ ...r, project_id: project.id, project_name: project.name })),
    next_cursor: null,
  }
}

export function publish(tasks: Task[], published: Map<string, string>, version: string, at: string) {
  published.set(version, at)
  for (const t of tasks) {
    if (t.target_release === 'next') t.target_release = version
    if (t.target_release === version && t.state === 'done') t.released_in ??= version
  }
}
