// SPDX-License-Identifier: Elastic-2.0

import { useInfiniteQuery, useQuery } from '@pinia/colada'
import type { EntryKey, QueryCache, UseQueryEntry } from '@pinia/colada'
import type { MaybeRefOrGetter } from 'vue'
import type { Schemas } from '@windkraft/api-client'
import type { MetricsRange } from '../utils/runner-metrics'

// Every server read of the app. The first part of each key is a root that the
// live events invalidate: see utils/live-events.ts.

interface Page<T> {
  items: T[]
  next_cursor: string | null
}

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

/**
 * Ends a read of an entry whose key has no ID. Colada starts one when the ID arrives just before a
 * refetch: `enabled` has the new ID, and the query is still on the old key. The entry stays pending,
 * without a request and without an error, because other components can share it.
 */
async function skip<T>(context: { entry: UseQueryEntry<T>; queryCache: QueryCache }): Promise<never> {
  // Colada registers the read only after this function has started, so a cancel before that does nothing.
  await Promise.resolve()
  context.queryCache.cancel(context.entry)
  throw new Error('The query has no ID')
}

function useCursorList<T, P extends Page<T>>(
  key: () => EntryKey,
  fetchPage: (cursor: string | null, signal: AbortSignal, key: EntryKey) => Promise<P>,
  /** `all` reads every page, for lists the app needs whole: names and filter options. */
  options: { all?: boolean; enabled?: () => boolean } = {},
) {
  const query = useInfiniteQuery({
    key,
    enabled: () => options.enabled?.() ?? true,
    query: ({ pageParam, signal, entry }) => fetchPage(pageParam, signal, entry.key),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.next_cursor,
  })
  if (options.all) {
    watch(
      () => query.hasNextPage.value && query.asyncStatus.value === 'idle' && query.status.value !== 'error',
      (more) => {
        if (more) void query.loadNextPage()
      },
      { immediate: true },
    )
  }
  const pages = computed(() => query.data.value?.pages ?? [])
  const items = computed(() => pages.value.flatMap((page) => page.items))
  return { query, pages, items }
}

/**
 * The label of the installation. It does not go stale, but the open of the event stream reads it
 * again, as it reads every query. It needs no session, and nothing waits for it: without an answer
 * there is no label.
 */
export function useInstanceQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['instance'],
    query: async ({ signal }) => body(await $api.GET('/instance', { signal })),
    staleTime: Number.POSITIVE_INFINITY,
    gcTime: Number.POSITIVE_INFINITY,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}

export interface TaskFilters {
  project_id?: string
  states?: Schemas['TaskState'][]
  step_statuses?: Schemas['StepStatus'][]
  priority?: Schemas['Priority']
  release?: string
  q?: string
}

export function useInboxQuery(audience: Schemas['AttentionAudience'] = 'person') {
  const { $api } = useNuxtApp()
  const list = useCursorList<Schemas['InboxItem'], Schemas['InboxList']>(
    () => ['inbox', audience],
    async (cursor, signal) =>
      body(
        await $api.GET('/inbox', {
          params: { query: { audience, limit: 50, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
  const total = computed(() => list.pages.value.at(-1)?.total ?? 0)
  return { ...list, total }
}

/** The finished tasks nobody marked as seen. Under `inbox`, so the events of the inbox read it again. */
export function useInboxDoneQuery() {
  const { $api } = useNuxtApp()
  const list = useCursorList<Schemas['InboxDoneItem'], Schemas['InboxDoneList']>(
    () => ['inbox', 'done'],
    async (cursor, signal) =>
      body(
        await $api.GET('/inbox/done', {
          params: { query: { limit: 50, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
  const total = computed(() => list.pages.value.at(-1)?.total ?? 0)
  return { ...list, total }
}

export function useTaskListQuery(
  filters: MaybeRefOrGetter<TaskFilters>,
  options: { all?: boolean; enabled?: () => boolean } = {},
) {
  const { $api } = useNuxtApp()
  const list = useCursorList<Schemas['TaskSummary'], Schemas['TaskList']>(
    () => ['tasks', toValue(filters)],
    async (cursor, signal, key) => {
      const f = key[1] as TaskFilters
      return body(
        await $api.GET('/tasks', {
          params: {
            query: {
              limit: 50,
              ...(cursor ? { cursor } : {}),
              ...(f.project_id ? { project_id: f.project_id } : {}),
              ...(f.states?.length ? { state: f.states } : {}),
              ...(f.step_statuses?.length ? { step_status: f.step_statuses } : {}),
              ...(f.priority ? { priority: f.priority } : {}),
              ...(f.release ? { release: f.release } : {}),
              ...(f.q ? { q: f.q } : {}),
            },
          },
          signal,
        }),
      )
    },
    options,
  )
  // The matches of the search that the filters hide. The first page has the number.
  const hidden = computed(() => list.pages.value[0]?.hidden_matches ?? 0)
  return { ...list, hidden }
}

/**
 * The tasks of every project that are not finished and match the text, as the search of the task
 * list matches and orders them. It asks only while the picker is open.
 */
export function useTaskSearchQuery(text: MaybeRefOrGetter<string>, enabled: MaybeRefOrGetter<boolean>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['tasks', 'search', toValue(text).trim()],
    enabled: () => toValue(enabled),
    query: async ({ signal, entry }) => {
      const q = entry.key[2] as string
      return body(
        await $api.GET('/tasks', {
          params: {
            query: { limit: 20, state: ['backlog', 'new', 'active', 'needs_attention'], ...(q ? { q } : {}) },
          },
          signal,
        }),
      ).items
    },
  })
}

export function useTaskQuery(id: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['task', toValue(id)],
    enabled: () => toValue(id) !== null,
    query: async (context) => {
      const id = context.entry.key[1] as string | null
      if (id === null) return skip(context)
      return body(
        await $api.GET('/tasks/{task_id}', { params: { path: { task_id: id } }, signal: context.signal }),
      )
    },
  })
}

/** The rounds of opinions on a task, newest first. A change of the task reads them again. */
export function useOpinionRoundsQuery(id: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['OpinionRound'], Schemas['OpinionRoundList']>(
    () => ['task', toValue(id), 'opinions'],
    async (cursor, signal, key) =>
      body(
        await $api.GET('/tasks/{task_id}/opinions', {
          params: {
            path: { task_id: key[1] as string },
            query: { limit: 20, ...(cursor ? { cursor } : {}) },
          },
          signal,
        }),
      ),
  )
}

export function useCommentsQuery(id: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Comment'], Schemas['CommentList']>(
    () => ['task', toValue(id), 'comments'],
    async (cursor, signal, key) =>
      body(
        await $api.GET('/tasks/{task_id}/comments', {
          params: {
            path: { task_id: key[1] as string },
            query: { limit: 50, ...(cursor ? { cursor } : {}) },
          },
          signal,
        }),
      ),
  )
}

export interface SessionFilters {
  running?: boolean
  task_id?: string
  runner_id?: string
  project_id?: string
}

export function useSessionListQuery(
  filters: MaybeRefOrGetter<SessionFilters>,
  options: { all?: boolean } = {},
) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Session'], Schemas['SessionList']>(
    () => ['sessions', toValue(filters)],
    async (cursor, signal, key) => {
      const f = key[1] as SessionFilters
      return body(
        await $api.GET('/sessions', {
          params: {
            query: {
              limit: 50,
              ...(cursor ? { cursor } : {}),
              ...(f.running ? { running: true } : {}),
              ...(f.task_id ? { task_id: f.task_id } : {}),
              ...(f.runner_id ? { runner_id: f.runner_id } : {}),
              ...(f.project_id ? { project_id: f.project_id } : {}),
            },
          },
          signal,
        }),
      )
    },
    options,
  )
}

export function useSessionQuery(id: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['session', toValue(id)],
    enabled: () => toValue(id) !== null,
    query: async (context) => {
      const id = context.entry.key[1] as string | null
      if (id === null) return skip(context)
      return body(
        await $api.GET('/sessions/{session_id}', {
          params: { path: { session_id: id } },
          signal: context.signal,
        }),
      )
    },
  })
}

/** The sessions of a task, for the link to the terminal of the step that runs. Off until `enabled`. */
export function useTaskSessionsQuery(
  taskId: MaybeRefOrGetter<string | null>,
  enabled: MaybeRefOrGetter<boolean>,
) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['sessions', 'of-task', toValue(taskId)],
    enabled: () => toValue(taskId) !== null && toValue(enabled),
    query: async (context) => {
      const id = context.entry.key[2] as string | null
      if (id === null) return skip(context)
      return body(
        await $api.GET('/sessions', {
          params: { query: { limit: 50, task_id: id } },
          signal: context.signal,
        }),
      ).items
    },
  })
}

/** The releases of a project: next first, then the versions, highest first. */
export function useReleaseListQuery(projectId: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Release'], Schemas['ReleaseList']>(
    () => ['releases', toValue(projectId)],
    // The ID comes from the key: the project can change before Vue moves the query to its new key.
    async (cursor, signal, [, id]) => {
      // For the same reason a refetch can reach the entry without a project.
      if (!id) throw new Error('There is no project to read the releases of')
      return body(
        await $api.GET('/projects/{project_id}/releases', {
          params: { path: { project_id: String(id) }, query: { limit: 200, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      )
    },
    { all: true, enabled: () => !!toValue(projectId) },
  )
}

/**
 * How many releases the projects published on a day, from the whole release list of each: the list of all
 * projects leaves older ones out. `failed` counts the projects whose list could not be read. Only the event of
 * a project reads it again, as one comes with every published release.
 */
export function useReleasesOnDayQuery(
  projectIds: MaybeRefOrGetter<string[] | null>,
  day: MaybeRefOrGetter<{ date: string; timeZone: string } | null>,
) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => {
      const on = toValue(day)
      return ['releases-today', on?.date ?? null, on?.timeZone ?? null, toValue(projectIds)]
    },
    enabled: () => toValue(projectIds) !== null && toValue(day) !== null,
    placeholderData: (previous: PublishedOnDay | undefined) => previous,
    query: async (context) => {
      const [, date, timeZone, ids] = context.entry.key as readonly [
        string,
        string | null,
        string | null,
        string[] | null,
      ]
      if (date === null || timeZone === null || ids === null) return skip(context)
      return countPublished(ids, { date, timeZone }, async (project_id, cursor) =>
        body(
          await $api.GET('/projects/{project_id}/releases', {
            params: { path: { project_id }, query: { limit: 200, ...(cursor ? { cursor } : {}) } },
            signal: context.signal,
          }),
        ),
      )
    },
  })
}

/**
 * The open and latest releases of all projects, read whole. Without `wanted` it asks the server
 * nothing.
 */
export function useAllReleasesQuery(wanted: MaybeRefOrGetter<boolean>) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['ProjectRelease'], Schemas['ProjectReleaseList']>(
    () => ['releases', 'all'],
    async (cursor, signal) =>
      body(
        await $api.GET('/releases', {
          params: { query: { limit: 200, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
    { all: true, enabled: () => toValue(wanted) },
  )
}

export function useReleaseQuery(
  projectId: MaybeRefOrGetter<string | null>,
  release: MaybeRefOrGetter<string | null>,
) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['releases', toValue(projectId), toValue(release)],
    enabled: () => toValue(projectId) !== null && toValue(release) !== null,
    query: async (context) => {
      const [, id, name] = context.entry.key as readonly (string | null)[]
      if (id == null || name == null) return skip(context)
      return body(
        await $api.GET('/projects/{project_id}/releases/{release}', {
          params: { path: { project_id: id, release: name } },
          signal: context.signal,
        }),
      )
    },
  })
}

/** One project, also an archived one, which the project list does not hold. */
export function useProjectQuery(id: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['projects', toValue(id)],
    enabled: () => toValue(id) !== null,
    query: async (context) => {
      const id = context.entry.key[1] as string | null
      if (id === null) return skip(context)
      return body(
        await $api.GET('/projects/{project_id}', {
          params: { path: { project_id: id } },
          signal: context.signal,
        }),
      )
    },
  })
}

export function useProjectListQuery(archived: MaybeRefOrGetter<boolean>) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Project'], Schemas['ProjectList']>(
    () => ['projects', { archived: toValue(archived) }],
    async (cursor, signal, key) =>
      body(
        await $api.GET('/projects', {
          params: {
            query: {
              limit: 200,
              ...(cursor ? { cursor } : {}),
              ...((key[1] as { archived: boolean }).archived ? { archived: true } : {}),
            },
          },
          signal,
        }),
      ),
    { all: true },
  )
}

/** Every priority group in its order. The key starts with `projects`, so that a project event reads it again. */
export function usePriorityGroupsQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['projects', 'priority-groups'],
    query: async ({ signal }) => body(await $api.GET('/priority-groups', { signal })).items,
  })
}

export function useWorkflowListQuery() {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Workflow'], Schemas['WorkflowList']>(
    () => ['workflows'],
    async (cursor, signal) =>
      body(
        await $api.GET('/workflows', {
          params: { query: { limit: 200, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
    { all: true },
  )
}

export function useRunnerListQuery() {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Runner'], Schemas['RunnerList']>(
    () => ['runners'],
    async (cursor, signal) =>
      body(
        await $api.GET('/runners', {
          params: { query: { limit: 200, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
}

/** One runner, or nothing while there is no ID. Runner events refresh it: the key starts with `runners`. */
export function useRunnerQuery(id: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['runners', toValue(id) ?? ''],
    enabled: () => !!toValue(id),
    query: async (context) => {
      const id = context.entry.key[1] as string
      if (!id) return skip(context)
      return body(
        await $api.GET('/runners/{runner_id}', {
          params: { path: { runner_id: id } },
          signal: context.signal,
        }),
      )
    },
  })
}

export function useHostListQuery() {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Host'], Schemas['HostList']>(
    () => ['hosts'],
    async (cursor, signal) =>
      body(
        await $api.GET('/hosts', {
          params: { query: { limit: 200, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
}

/** Every host, all pages: the dialogs of the stored login name the hosts a change reaches. */
export function useAllHostsQuery() {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Host'], Schemas['HostList']>(
    () => ['hosts', 'all'],
    async (cursor, signal) =>
      body(
        await $api.GET('/hosts', {
          params: { query: { limit: 200, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
    { all: true },
  )
}

/** The stored GitHub login, without its secrets. */
export function useRunnerLoginQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: ['runner-login'],
    query: async ({ signal }) => body(await $api.GET('/runner-login', { signal })),
  })
}

/**
 * The samples of the host of a runner in buckets. Runner events refresh it: the key starts with `runners`.
 * A read waits for a read of the runner list that is in flight: the metrics of a deleted runner
 * answer 404, and its card is there until the new list arrives.
 */
export function useRunnerMetricsQuery(
  id: MaybeRefOrGetter<string | null>,
  range: MaybeRefOrGetter<MetricsRange>,
) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['runners', toValue(id), 'metrics', toValue(range)],
    enabled: () => toValue(id) !== null,
    query: async (context) => {
      const { signal, queryCache, entry } = context
      const [, runner, , span] = entry.key as readonly [string, string | null, string, MetricsRange]
      if (runner === null) return skip(context)
      // One invalidation starts all its reads in the same tick, in any order.
      await Promise.resolve()
      const list = queryCache.get(['runners'])?.pending
      if (list) {
        await list.refreshCall.catch(() => {})
        // The card of a runner that is gone unmounts now, and that aborts this read.
        await nextTick()
      }
      signal.throwIfAborted()
      return body(
        await $api.GET('/runners/{runner_id}/metrics', {
          params: { path: { runner_id: runner }, query: { range: span } },
          signal,
        }),
      )
    },
  })
}

/**
 * One sign-in of a runner. Runner events refresh it: the key starts with `runners`. It reads only
 * while an ID is given, and it keeps nothing once the dialog drops the ID.
 */
export function useSignInQuery(
  runnerId: MaybeRefOrGetter<string>,
  signInId: MaybeRefOrGetter<string | null>,
) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['runners', toValue(runnerId), 'sign-ins', toValue(signInId)],
    enabled: () => toValue(signInId) !== null,
    gcTime: 0,
    query: async (context) => {
      const [, runner, , signIn] = context.entry.key as readonly [string, string, string, string | null]
      if (signIn === null) return skip(context)
      return body(
        await $api.GET('/runners/{runner_id}/sign-ins/{sign_in_id}', {
          params: { path: { runner_id: runner, sign_in_id: signIn } },
          signal: context.signal,
        }),
      )
    },
  })
}

export function useBoardQuery(
  projectId: MaybeRefOrGetter<string | null>,
  release: MaybeRefOrGetter<string | null> = null,
  q: MaybeRefOrGetter<string | undefined> = undefined,
) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['board', toValue(projectId), toValue(release), toValue(q) ?? null],
    enabled: () => toValue(projectId) !== null,
    query: async (context) => {
      const [, id, version, text] = context.entry.key as readonly [
        string,
        string | null,
        string | null,
        string | null,
      ]
      if (id === null) return skip(context)
      return body(
        await $api.GET('/projects/{project_id}/board', {
          params: {
            path: { project_id: id },
            query: {
              ...(version ? { release: version } : {}),
              ...(text ? { q: text } : {}),
            },
          },
          signal: context.signal,
        }),
      )
    },
  })
}

export function useSchedulerQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['scheduler'],
    query: async ({ signal }) => body(await $api.GET('/scheduler', { signal })),
  })
}

/** The filters of a usage report: a project id and an account name. Empty or missing does not narrow. */
export interface UsageFilters {
  project?: string | null
  account?: string | null
  /** Whose usage counts. Without it the server takes both. */
  sessions?: Schemas['UsageSessions'] | null
}

type UsageGroupBy = NonNullable<Schemas['UsageReport']['group_by']>

const filterQuery = (filters: UsageFilters) => ({
  ...(filters.project ? { project: filters.project } : {}),
  ...(filters.account ? { account: filters.account } : {}),
  ...(filters.sessions ? { sessions: filters.sessions } : {}),
})

/** The sessions outside windkraft in a range of UTC days, by computer, account and model. */
export function useExternalUsageQuery(
  range: MaybeRefOrGetter<{ from: string; to: string; account: string | null }>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['ExternalUsageReport']>({
    key: () => ['usage', 'external', toValue(range)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to, account } = entry.key[2] as { from: string; to: string; account: string | null }
      return body(
        await $api.GET('/usage/external', {
          params: { query: { from, to, ...filterQuery({ account }) } },
          signal,
        }),
      )
    },
  })
}

/** The computers that report usage. The list never holds a token. */
export function useUsageReportersQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['usage-reporters'],
    query: async ({ signal }) => body(await $api.GET('/usage/reporters', { signal })).items,
  })
}

/** The usage of the runs by day. The range is in UTC days, the group is empty or a dimension. */
export function useUsageQuery(
  range: MaybeRefOrGetter<{ from: string; to: string; group: string } & UsageFilters>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['UsageReport']>({
    key: () => ['usage', 'report', toValue(range)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to, group, ...filters } = entry.key[2] as {
        from: string
        to: string
        group: string
      } & UsageFilters
      return body(
        await $api.GET('/usage', {
          params: {
            query: {
              from,
              to,
              group_by: group === '' ? undefined : (group as UsageGroupBy),
              ...filterQuery(filters),
            },
          },
          signal,
        }),
      )
    },
  })
}

/** The usage in buckets over a window, split by a dimension. Under `usage`, so the events of a run read it again. */
export function useUsageSeriesQuery(
  window: MaybeRefOrGetter<
    {
      from: string
      to: string
      bucket: Schemas['UsageSeries']['bucket']
      group: string
    } & UsageFilters
  >,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['UsageSeries']>({
    key: () => ['usage', 'series', toValue(window)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to, bucket, group, ...filters } = entry.key[2] as {
        from: string
        to: string
        bucket: Schemas['UsageSeries']['bucket']
        group: string
      } & UsageFilters
      return body(
        await $api.GET('/usage/series', {
          params: {
            query: {
              from,
              to,
              bucket,
              group_by: group === '' ? undefined : (group as UsageGroupBy),
              ...filterQuery(filters),
            },
          },
          signal,
        }),
      )
    },
  })
}

/** What a run report asks: the range with its bucket and the filters. */
export interface RunReportQuery {
  from: string
  to: string
  bucket: Schemas['RunActivity']['bucket']
  project?: string | null
  account?: string | null
  runner?: string | null
}

const runReportQuery = (q: RunReportQuery) => ({
  from: q.from,
  to: q.to,
  bucket: q.bucket,
  ...filterQuery(q),
  ...(q.runner ? { runner: q.runner } : {}),
})

/** How many runs were live over time. Under `runs`, so the events of a run read it again. */
export function useRunActivityQuery(
  query: MaybeRefOrGetter<RunReportQuery & { group: Schemas['RunGroupBy'] }>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['RunActivity']>({
    key: () => ['runs', 'activity', toValue(query)],
    enabled: () => toValue(enabled),
    // The range moves with every new bucket: the answer on the screen stays until the next one is there.
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const q = entry.key[2] as RunReportQuery & { group: Schemas['RunGroupBy'] }
      return body(
        await $api.GET('/runs/activity', {
          params: { query: { ...runReportQuery(q), group_by: q.group } },
          signal,
        }),
      )
    },
  })
}

/** How runs ended over time, with the newest ones that hit their time limit. */
export function useRunEndingsQuery(
  query: MaybeRefOrGetter<RunReportQuery>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['RunEndings']>({
    key: () => ['runs', 'endings', toValue(query)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/runs/endings', {
          params: { query: runReportQuery(entry.key[2] as RunReportQuery) },
          signal,
        }),
      ),
  })
}

/**
 * The numbers of today. They have a key of their own, which the events of tasks and runs read again. The
 * caller refetches them each minute too, because the day can change without an event.
 */
export function useActivityTodayQuery(query: MaybeRefOrGetter<{ project?: string | null }>) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['ActivityToday']>({
    key: () => ['activity-today', toValue(query)],
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { project } = entry.key[1] as { project?: string | null }
      return inViewerZone(async (time_zone) =>
        body(
          await $api.GET('/activity/today', {
            params: { query: { time_zone, ...(project ? { project } : {}) } },
            signal,
          }),
        ),
      )
    },
  })
}

type ActivitySpan = Pick<RunReportQuery, 'from' | 'to' | 'bucket'>

/** The open tasks by state and the waiting times. */
export function useTaskActivityQuery(
  query: MaybeRefOrGetter<ActivitySpan & { project?: string | null }>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['TaskActivity']>({
    key: () => ['activity', 'tasks', toValue(query)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to, bucket, project } = entry.key[2] as ActivitySpan & { project?: string | null }
      return inViewerZone(async (time_zone) =>
        body(
          await $api.GET('/activity/tasks', {
            params: { query: { from, to, bucket, time_zone, ...(project ? { project } : {}) } },
            signal,
          }),
        ),
      )
    },
  })
}

/** The load of the hosts, the slots and the quota. */
export function useResourceActivityQuery(
  query: MaybeRefOrGetter<ActivitySpan & { runner?: string | null; account?: string | null }>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['ResourceActivity']>({
    key: () => ['activity', 'resources', toValue(query)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to, bucket, runner, account } = entry.key[2] as ActivitySpan & {
        runner?: string | null
        account?: string | null
      }
      return body(
        await $api.GET('/activity/resources', {
          params: {
            query: { from, to, bucket, ...(runner ? { runner } : {}), ...(account ? { account } : {}) },
          },
          signal,
        }),
      )
    },
  })
}

/** What was left of one limit of each account over time. */
export function useLimitActivityQuery(
  query: MaybeRefOrGetter<{ from: string; to: string; window: string; account?: string | null }>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['LimitActivity']>({
    key: () => ['activity', 'limits', toValue(query)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to, window, account } = entry.key[2] as {
        from: string
        to: string
        window: string
        account?: string | null
      }
      return body(
        await $api.GET('/activity/limits', {
          params: { query: { from, to, window, ...(account ? { account } : {}) } },
          signal,
        }),
      )
    },
  })
}

/** What the orchestrator does and costs, over the whole installation. */
export function useOrchestratorActivityQuery(
  query: MaybeRefOrGetter<Pick<ActivitySpan, 'from' | 'to'>>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['OrchestratorActivity']>({
    key: () => ['activity', 'orchestrator', toValue(query)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to } = entry.key[2] as Pick<ActivitySpan, 'from' | 'to'>
      return body(await $api.GET('/activity/orchestrator', { params: { query: { from, to } }, signal }))
    },
  })
}

/** What holds the work up, over the whole installation. */
export function useActivityReadingQuery(
  query: MaybeRefOrGetter<Pick<ActivitySpan, 'from' | 'to'>>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['ActivityReading']>({
    key: () => ['activity', 'reading', toValue(query)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) => {
      const { from, to } = entry.key[2] as Pick<ActivitySpan, 'from' | 'to'>
      return body(await $api.GET('/activity/reading', { params: { query: { from, to } }, signal }))
    },
  })
}

/** What both reads of the statistics take. */
export type StatisticsQuery = Omit<RunReportQuery, 'bucket'> & { group: Schemas['StatisticsGroupBy'] }

const statisticsParams = (q: StatisticsQuery) => ({
  from: q.from,
  to: q.to,
  group_by: q.group,
  ...filterQuery(q),
  ...(q.runner ? { runner: q.runner } : {}),
})

/** Returns, rounds, failures, repeats and findings. Under `runs`, so the events of a run read it again. */
export function useRunStatisticsQuery(
  query: MaybeRefOrGetter<StatisticsQuery>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['RunStatistics']>({
    key: () => ['runs', 'statistics', toValue(query)],
    enabled: () => toValue(enabled),
    placeholderData: (previous) => previous,
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/runs/statistics', {
          params: { query: statisticsParams(entry.key[2] as StatisticsQuery) },
          signal,
        }),
      ),
  })
}

/** The tasks behind one number of the statistics. */
export function useStatisticsTasksQuery(
  query: MaybeRefOrGetter<StatisticsQuery & StatisticsSelection>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['StatisticsTaskList']>({
    key: () => ['runs', 'statistics-tasks', toValue(query)],
    enabled: () => toValue(enabled),
    query: async ({ signal, entry }) => {
      const q = entry.key[2] as StatisticsQuery & StatisticsSelection
      return body(
        await $api.GET('/runs/statistics/tasks', {
          params: {
            query: {
              ...statisticsParams(q),
              metric: q.metric,
              ...(q.key ? { key: q.key } : {}),
              ...(q.reason ? { reason: q.reason } : {}),
              ...(q.check ? { check: q.check } : {}),
            },
          },
          signal,
        }),
      )
    },
  })
}

/** How often a task was sent back to an earlier step, and why. */
export function useTaskRoundsQuery(id: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['TaskRounds']>({
    // The key starts with the task, so a change of the task reads the rounds again.
    key: () => ['task', toValue(id), 'rounds'],
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/tasks/{task_id}/rounds', {
          params: { path: { task_id: entry.key[1] as string } },
          signal,
        }),
      ),
  })
}

/** The usage of the runs of one task by step. */
export function useTaskUsageQuery(id: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useQuery({
    // The key starts with the task, so a change of the task reads the usage again.
    key: () => ['task', toValue(id), 'usage'],
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/tasks/{task_id}/usage', {
          params: { path: { task_id: entry.key[1] as string } },
          signal,
        }),
      ),
  })
}

/** The budgets of the accounts with what they spent today and this month. */
export function useBudgetsQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['budgets'],
    query: async ({ signal }) => body(await $api.GET('/budgets', { signal })),
  })
}

/** What a person must change before runs start. */
export function useRunBlockersQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['run-blockers'],
    query: async ({ signal }) => body(await $api.GET('/run-blockers', { signal })),
  })
}

/**
 * The provider accounts with their limits, usage, runners and the reason that blocks each. The limits move
 * when a run reports, and a reset time passes without an event, so the query reads again every minute.
 */
export function useProviderAccountsQuery(enabled: MaybeRefOrGetter<boolean> = true) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['provider-accounts'],
    enabled: () => toValue(enabled),
    query: async ({ signal }) => body(await $api.GET('/provider-accounts', { signal })),
  })
}

/** The API tokens of the signed-in person. The list never holds a token itself. */
export function useApiTokensQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['api-tokens'],
    query: async ({ signal }) => body(await $api.GET('/me/tokens', { signal })).items,
  })
}

/** The mode, the authority and the token of the orchestrator, without the token value. */
export function useOrchestratorQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['orchestrator'],
    query: async ({ signal }) => body(await $api.GET('/orchestrator', { signal })),
  })
}

export interface OrchestratorLogFilters {
  state?: Schemas['OrchestratorEntryState']
  key?: Schemas['OrchestratorKey']
  task_id?: string
}

/** The log of the orchestrator, newest first. `all` reads every page: no proposal stays out of sight. */
export function useOrchestratorLogQuery(
  filters: MaybeRefOrGetter<OrchestratorLogFilters>,
  options: { all?: boolean } = {},
) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['OrchestratorLogEntry'], Schemas['OrchestratorLogList']>(
    () => ['orchestrator-log', { ...toValue(filters) }],
    async (cursor, signal, key) =>
      body(
        await $api.GET('/orchestrator/log', {
          params: {
            query: { ...(key[1] as OrchestratorLogFilters), limit: 50, ...(cursor ? { cursor } : {}) },
          },
          signal,
        }),
      ),
    options,
  )
}

/** The number of items that wait for a person, for the badge of the navigation. */
export function useInboxCountQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['inbox', 'count'],
    query: async ({ signal }) =>
      body(await $api.GET('/inbox', { params: { query: { audience: 'person', limit: 1 } }, signal })).total,
  })
}

export function useWorkflowQuery(id: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['workflows', toValue(id)],
    enabled: () => toValue(id) !== null,
    query: async (context) => {
      const id = context.entry.key[1] as string | null
      if (id === null) return skip(context)
      return body(
        await $api.GET('/workflows/{workflow_id}', {
          params: { path: { workflow_id: id } },
          signal: context.signal,
        }),
      )
    },
  })
}

/** The workflow as YAML text, as the export answers it. */
export function useWorkflowExportQuery(id: MaybeRefOrGetter<string>, enabled: MaybeRefOrGetter<boolean>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['workflows', toValue(id), 'export'],
    enabled: () => toValue(enabled),
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/workflows/{workflow_id}/export', {
          params: { path: { workflow_id: entry.key[1] as string } },
          parseAs: 'text',
          signal,
        }),
      ) as string,
  })
}

/** How a copy differs from the current text of the workflow it came from. */
export function useWorkflowComparisonQuery(id: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['workflows', toValue(id), 'compare'],
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/workflows/{workflow_id}/compare', {
          params: { path: { workflow_id: entry.key[1] as string } },
          signal,
        }),
      ),
  })
}

/** The revision of a workflow that a task runs on. */
export function useWorkflowRevisionQuery(
  task: MaybeRefOrGetter<Pick<Schemas['Task'], 'workflow_id' | 'workflow_revision'> | null | undefined>,
) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => [
      'workflows',
      toValue(task)?.workflow_id ?? null,
      'revisions',
      toValue(task)?.workflow_revision ?? null,
    ],
    enabled: () => !!toValue(task),
    query: async (context) => {
      const [, id, , number] = context.entry.key as readonly [string, string | null, string, number | null]
      if (id === null || number === null) return skip(context)
      return body(
        await $api.GET('/workflows/{workflow_id}/revisions/{number}', {
          params: {
            path: {
              workflow_id: id,
              number,
            },
          },
          signal: context.signal,
        }),
      )
    },
  })
}

export function useSettingsQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['settings'],
    query: async ({ signal }) => body(await $api.GET('/settings', { signal })),
  })
}

/** Every source and the kinds this installation has credentials for. */
export function useSourceListQuery() {
  const { $api } = useNuxtApp()
  const list = useCursorList<Schemas['Source'], Schemas['SourceList']>(
    () => ['sources'],
    async (cursor, signal) =>
      body(
        await $api.GET('/sources', {
          params: { query: { limit: 100, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
    { all: true },
  )
  const availableKinds = computed(() => list.pages.value[0]?.available_kinds ?? [])
  return { ...list, availableKinds }
}

export function useIncomingListQuery(state: MaybeRefOrGetter<Schemas['IncomingState'] | undefined>) {
  const { $api } = useNuxtApp()
  const list = useCursorList<Schemas['IncomingItem'], Schemas['IncomingItemList']>(
    () => ['incoming', 'list', toValue(state) ?? 'all'],
    async (cursor, signal, key) => {
      const s = key[2] as Schemas['IncomingState'] | 'all'
      return body(
        await $api.GET('/incoming', {
          params: {
            query: { limit: 50, ...(cursor ? { cursor } : {}), ...(s === 'all' ? {} : { state: s }) },
          },
          signal,
        }),
      )
    },
  )
  const waiting = computed(() => list.pages.value.at(-1)?.waiting_count ?? 0)
  return { ...list, waiting }
}

/** How many incoming items wait for a person, for the navigation. */
export function useIncomingCountQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['incoming', 'count'],
    query: async ({ signal }) =>
      body(await $api.GET('/incoming', { params: { query: { limit: 1 } }, signal })).waiting_count,
  })
}

/** The time zone of the browser: the server counts the days of the conversation in it. */
const timeZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone

/** The conversation, newest first. With `search` it holds the matching messages only. */
export function useOrchestratorMessagesQuery(search: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['OrchestratorMessage'], Schemas['OrchestratorMessageList']>(
    () => ['orchestrator-messages', 'list', toValue(search)],
    async (cursor, signal, key) => {
      const q = key[2] as string
      return body(
        await $api.GET('/orchestrator/messages', {
          params: {
            query: { limit: 30, time_zone: timeZone(), ...(q ? { q } : {}), ...(cursor ? { cursor } : {}) },
          },
          signal,
        }),
      )
    },
  )
}

/** One message with its whole text. It is read only when a person asks for it. */
export function useOrchestratorMessageQuery(id: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['orchestrator-messages', 'one', toValue(id)],
    enabled: () => toValue(id) !== null,
    query: async (context) => {
      const id = context.entry.key[2] as string | null
      if (id === null) return skip(context)
      return body(
        await $api.GET('/orchestrator/messages/{message_id}', {
          params: { path: { message_id: id } },
          signal: context.signal,
        }),
      )
    },
  })
}

/** The turns of the built-in orchestrator, newest first. */
export function useOrchestratorTurnsQuery() {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['OrchestratorTurn'], Schemas['OrchestratorTurnList']>(
    () => ['orchestrator-turns'],
    async (cursor, signal) =>
      body(
        await $api.GET('/orchestrator/turns', {
          params: { query: { limit: 20, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
}

export function useOrchestratorRulesQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['orchestrator-rules'],
    query: async ({ signal }) => body(await $api.GET('/orchestrator/rules', { signal })),
  })
}

/** The usage reviews, newest first, without their numbers. Under `usage-reviews`, which its events read again. */
export function useUsageReviewsQuery() {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['UsageReview'], Schemas['UsageReviewList']>(
    () => ['usage-reviews', 'list'],
    async (cursor, signal) =>
      body(
        await $api.GET('/usage/reviews', {
          params: { query: { limit: 20, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
}

/** One usage review with the numbers its run read. */
export function useUsageReviewQuery(id: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['usage-reviews', 'detail', toValue(id)],
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/usage/reviews/{review_id}', {
          params: { path: { review_id: entry.key[2] as string } },
          signal,
        }),
      ),
  })
}

export interface DecisionFilters {
  project_id?: string
  scope?: Schemas['DecisionScope']
  status?: Schemas['DecisionStatus'][]
  q?: string
}

/** The decision records without their text. A search answers its best matches in one page. */
export function useDecisionListQuery(filters: MaybeRefOrGetter<DecisionFilters>) {
  const { $api } = useNuxtApp()
  return useCursorList<Schemas['Decision'], Schemas['DecisionList']>(
    () => ['decisions', 'list', toValue(filters)],
    async (cursor, signal, key) =>
      body(
        await $api.GET('/decisions', {
          params: { query: { ...(key[2] as DecisionFilters), limit: 50, ...(cursor ? { cursor } : {}) } },
          signal,
        }),
      ),
  )
}

/** One decision record with its text. */
export function useDecisionQuery(id: MaybeRefOrGetter<string>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['decisions', 'one', toValue(id)],
    query: async ({ signal, entry }) =>
      body(
        await $api.GET('/decisions/{decision_id}', {
          params: { path: { decision_id: entry.key[2] as string } },
          signal,
        }),
      ),
  })
}

/** The concept of a project and what was read when. Off without a project. */
export function useConceptQuery(projectId: MaybeRefOrGetter<string | null>) {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['decisions', 'concept', toValue(projectId)],
    enabled: () => toValue(projectId) !== null,
    query: async (context) => {
      const id = context.entry.key[2] as string | null
      if (id === null) return skip(context)
      return body(
        await $api.GET('/projects/{project_id}/concept', {
          params: { path: { project_id: id } },
          signal: context.signal,
        }),
      )
    },
  })
}

export function useAttributionQuery(
  selection: () => {
    from: string
    to: string
    project?: string
    account?: string
    step?: string
    provider?: string
    workflow?: string
  } | null,
) {
  const { $api } = useNuxtApp()
  return useQuery<Schemas['UsageSummary']>({
    key: () => ['usage', 'summary', selection()],
    enabled: () => !!selection(),
    query: async (context) => {
      const query = context.entry.key[2] as ReturnType<typeof selection>
      if (!query) return skip(context)
      return body(await $api.GET('/usage/summary', { params: { query }, signal: context.signal }))
    },
  })
}
