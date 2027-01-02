// SPDX-License-Identifier: Elastic-2.0

import { PiniaColada, useInfiniteQuery, useQuery, useQueryCache } from '@pinia/colada'
import { createPinia } from 'pinia'
import { computed, createApp, effectScope, nextTick, ref, toValue, watch } from 'vue'
import type { Ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as queries from '../app/composables/useQueries'
import { countPublished } from '../app/utils/releases-today'

// The auto-imports of Nuxt that the queries name.
beforeEach(() => {
  vi.stubGlobal('computed', computed)
  vi.stubGlobal('nextTick', nextTick)
  vi.stubGlobal('toValue', toValue)
  vi.stubGlobal('watch', watch)
  vi.stubGlobal('useInfiniteQuery', useInfiniteQuery)
  vi.stubGlobal('useQuery', useQuery)
  vi.stubGlobal('countPublished', countPublished)
  vi.stubGlobal('inViewerZone', (ask: (zone: string) => unknown) => ask('UTC'))
})
afterEach(() => {
  vi.unstubAllGlobals()
})

/** Lets every answer that is ready arrive. */
const settle = () => new Promise((resolve) => setTimeout(resolve))

interface Params {
  path?: Record<string, unknown>
  query?: Record<string, unknown>
}
interface Single {
  data: Ref<unknown>
  error: Ref<unknown>
  status: Ref<string>
  asyncStatus: Ref<string>
}
interface Paged extends Single {
  loadNextPage: () => Promise<unknown>
}
type Read = Single | { query: Paged }

const single = (read: Read): Single => ('query' in read ? read.query : read)

/** Two components with the same query. One stays on the first value, and the other moves. */
async function setup<T>(use: (value: () => T) => Read, start: T, movesFirst: boolean) {
  const requests: [path: string, params: Params][] = []
  const $api = {
    // Each answer holds what the request asked for. An aborted request fails, as in a browser.
    GET: vi.fn(async (path: string, { params, signal }: { params: Params; signal: AbortSignal }) => {
      requests.push([path, params])
      await Promise.resolve()
      signal.throwIfAborted()
      // The time is for the query that returns a count: it is another day in UTC than in Berlin.
      const asked = { path, params, published_at: '2027-01-01T23:30:00Z' }
      return { data: { asked, items: [asked], next_cursor: params.query?.cursor ? null : 'next' } }
    }),
  }
  vi.stubGlobal('useNuxtApp', () => ({ $api }))

  const value = ref(start) as Ref<T>
  const app = createApp({})
  const pinia = createPinia()
  app.use(pinia)
  app.use(PiniaColada, { queryOptions: { staleTime: 10_000 } })
  const mount = (read: () => T) => app.runWithContext(() => effectScope().run(() => use(read))!)
  const first = mount(() => (movesFirst ? value.value : start))
  const second = mount(() => (movesFirst ? start : value.value))
  const [stays, moves] = movesFirst ? [second, first] : [first, second]
  const cache = useQueryCache(pinia)
  await settle()

  return {
    requests,
    stays: single(stays),
    moves: single(moves),
    async loadNextPage() {
      if ('query' in stays) await stays.query.loadNextPage()
    },
    /** Changes the value just before the refetch: Vue has not yet moved the query to its new key. */
    async changeAndInvalidate(to: T) {
      value.value = to
      void cache.invalidateQueries()
      await settle()
    },
  }
}

interface Case {
  name: string
  check: (movesFirst: boolean) => Promise<void>
}

/** A query with two values, and the request that belongs to the first one. */
function query<T>(
  name: string,
  use: (value: () => T) => Read,
  a: T,
  b: T,
  path: string,
  params: Params,
): Case {
  return {
    name,
    async check(movesFirst) {
      const { requests, stays, moves, loadNextPage, changeAndInvalidate } = await setup(use, a, movesFirst)
      expect(requests[0]).toEqual([path, params])
      await loadNextPage()
      const answer = stays.data.value
      await changeAndInvalidate(b)
      expect(stays.data.value).toEqual(answer)
      expect(moves.status.value).toBe('success')
      expect(moves.data.value).not.toEqual(answer)
    },
  }
}

const range = { from: '2027-01-01', to: '2027-01-02' }
const later = { from: '2027-02-01', to: '2027-02-02' }
const day = { ...range, bucket: '1d' as const }
const laterDay = { ...later, bucket: '1d' as const }
const inUtc = { date: '2027-01-01', timeZone: 'UTC' }
const id = (name: string, value = 'a') => ({ path: { [name]: value } })

const cases: Case[] = [
  query(
    'useTaskListQuery',
    (v) => queries.useTaskListQuery(v),
    { q: 'a', project_id: 'p' },
    { q: 'b', project_id: 'p' },
    '/tasks',
    { query: { limit: 50, q: 'a', project_id: 'p' } },
  ),
  query('useTaskSearchQuery', (v) => queries.useTaskSearchQuery(v, true), ' a ', 'b', '/tasks', {
    query: { limit: 20, state: ['backlog', 'new', 'active', 'needs_attention'], q: 'a' },
  }),
  query('useTaskQuery', (v) => queries.useTaskQuery(v), 'a', 'b', '/tasks/{task_id}', id('task_id')),
  query(
    'useOpinionRoundsQuery',
    (v) => queries.useOpinionRoundsQuery(v),
    'a',
    'b',
    '/tasks/{task_id}/opinions',
    { ...id('task_id'), query: { limit: 20 } },
  ),
  query('useCommentsQuery', (v) => queries.useCommentsQuery(v), 'a', 'b', '/tasks/{task_id}/comments', {
    ...id('task_id'),
    query: { limit: 50 },
  }),
  query(
    'useSessionListQuery',
    (v) => queries.useSessionListQuery(v),
    { task_id: 'a' },
    { task_id: 'b' },
    '/sessions',
    { query: { limit: 50, task_id: 'a' } },
  ),
  query(
    'useSessionQuery',
    (v) => queries.useSessionQuery(v),
    'a',
    'b',
    '/sessions/{session_id}',
    id('session_id'),
  ),
  query('useTaskSessionsQuery', (v) => queries.useTaskSessionsQuery(v, true), 'a', 'b', '/sessions', {
    query: { limit: 50, task_id: 'a' },
  }),
  query(
    'useReleaseQuery',
    (v) =>
      queries.useReleaseQuery(
        () => v()[0]!,
        () => v()[1]!,
      ),
    ['a', '1'],
    ['b', '2'],
    '/projects/{project_id}/releases/{release}',
    { path: { project_id: 'a', release: '1' } },
  ),
  query(
    'useProjectQuery',
    (v) => queries.useProjectQuery(v),
    'a',
    'b',
    '/projects/{project_id}',
    id('project_id'),
  ),
  // It returns a count. With the projects, the date or the time zone of the second value, the first one gets another.
  query(
    'useReleasesOnDayQuery',
    (v) =>
      queries.useReleasesOnDayQuery(
        () => v().projects,
        () => v().day,
      ),
    { projects: ['a'], day: inUtc },
    { projects: ['b', 'c'], day: { date: '2027-01-03', timeZone: 'Europe/Berlin' } },
    '/projects/{project_id}/releases',
    { ...id('project_id'), query: { limit: 200 } },
  ),
  query('useProjectListQuery', (v) => queries.useProjectListQuery(v), true, false, '/projects', {
    query: { limit: 200, archived: true },
  }),
  query(
    'useRunnerQuery',
    (v) => queries.useRunnerQuery(v),
    'a',
    'b',
    '/runners/{runner_id}',
    id('runner_id'),
  ),
  query(
    'useRunnerMetricsQuery',
    (v) =>
      queries.useRunnerMetricsQuery(
        () => v().id,
        () => v().range,
      ),
    { id: 'a', range: '24h' as const },
    { id: 'b', range: '24h' as const },
    '/runners/{runner_id}/metrics',
    { ...id('runner_id'), query: { range: '24h' } },
  ),
  query(
    'useSignInQuery',
    (v) =>
      queries.useSignInQuery(
        () => v()[0]!,
        () => v()[1]!,
      ),
    ['a', '1'],
    ['b', '2'],
    '/runners/{runner_id}/sign-ins/{sign_in_id}',
    { path: { runner_id: 'a', sign_in_id: '1' } },
  ),
  query(
    'useBoardQuery',
    (v) =>
      queries.useBoardQuery(
        () => v()[0]!,
        () => v()[1]!,
        () => v()[2],
      ),
    ['a', '1', 'x'],
    ['b', '2', 'y'],
    '/projects/{project_id}/board',
    { ...id('project_id'), query: { release: '1', q: 'x' } },
  ),
  query(
    'useExternalUsageQuery',
    (v) => queries.useExternalUsageQuery(v),
    { ...range, account: 'x' },
    { ...later, account: 'x' },
    '/usage/external',
    { query: { ...range, account: 'x' } },
  ),
  query(
    'useUsageQuery',
    (v) => queries.useUsageQuery(v),
    { ...range, group: 'model', project: 'p' },
    { ...later, group: 'model', project: 'p' },
    '/usage',
    { query: { ...range, group_by: 'model', project: 'p' } },
  ),
  query(
    'useUsageSeriesQuery',
    (v) => queries.useUsageSeriesQuery(v),
    { ...day, group: 'model' },
    { ...laterDay, group: 'model' },
    '/usage/series',
    { query: { ...day, group_by: 'model' } },
  ),
  query(
    'useRunActivityQuery',
    (v) => queries.useRunActivityQuery(v),
    { ...day, group: 'runner' as const },
    { ...laterDay, group: 'runner' as const },
    '/runs/activity',
    { query: { ...day, group_by: 'runner' } },
  ),
  query('useRunEndingsQuery', (v) => queries.useRunEndingsQuery(v), day, laterDay, '/runs/endings', {
    query: day,
  }),
  query(
    'useActivityTodayQuery',
    (v) => queries.useActivityTodayQuery(v),
    { project: 'a' },
    { project: 'b' },
    '/activity/today',
    { query: { time_zone: 'UTC', project: 'a' } },
  ),
  query('useTaskActivityQuery', (v) => queries.useTaskActivityQuery(v), day, laterDay, '/activity/tasks', {
    query: { ...day, time_zone: 'UTC' },
  }),
  query(
    'useResourceActivityQuery',
    (v) => queries.useResourceActivityQuery(v),
    day,
    laterDay,
    '/activity/resources',
    { query: day },
  ),
  query(
    'useLimitActivityQuery',
    (v) => queries.useLimitActivityQuery(v),
    { ...range, window: 'week' },
    { ...later, window: 'week' },
    '/activity/limits',
    { query: { ...range, window: 'week' } },
  ),
  query(
    'useOrchestratorActivityQuery',
    (v) => queries.useOrchestratorActivityQuery(v),
    range,
    later,
    '/activity/orchestrator',
    { query: range },
  ),
  query(
    'useActivityReadingQuery',
    (v) => queries.useActivityReadingQuery(v),
    range,
    later,
    '/activity/reading',
    { query: range },
  ),
  query(
    'useRunStatisticsQuery',
    (v) => queries.useRunStatisticsQuery(v),
    { ...range, group: 'step' as const },
    { ...later, group: 'step' as const },
    '/runs/statistics',
    { query: { ...range, group_by: 'step' } },
  ),
  query(
    'useStatisticsTasksQuery',
    (v) => queries.useStatisticsTasksQuery(v),
    { ...range, group: 'step' as const, metric: 'returned' as const, key: 'a' },
    { ...range, group: 'step' as const, metric: 'returned' as const, key: 'b' },
    '/runs/statistics/tasks',
    { query: { ...range, group_by: 'step', metric: 'returned', key: 'a' } },
  ),
  query(
    'useTaskRoundsQuery',
    (v) => queries.useTaskRoundsQuery(v),
    'a',
    'b',
    '/tasks/{task_id}/rounds',
    id('task_id'),
  ),
  query(
    'useTaskUsageQuery',
    (v) => queries.useTaskUsageQuery(v),
    'a',
    'b',
    '/tasks/{task_id}/usage',
    id('task_id'),
  ),
  query(
    'useOrchestratorLogQuery',
    (v) => queries.useOrchestratorLogQuery(v),
    { task_id: 'a' },
    { task_id: 'b' },
    '/orchestrator/log',
    { query: { limit: 50, task_id: 'a' } },
  ),
  query(
    'useWorkflowQuery',
    (v) => queries.useWorkflowQuery(v),
    'a',
    'b',
    '/workflows/{workflow_id}',
    id('workflow_id'),
  ),
  query(
    'useWorkflowExportQuery',
    (v) => queries.useWorkflowExportQuery(v, true),
    'a',
    'b',
    '/workflows/{workflow_id}/export',
    id('workflow_id'),
  ),
  query(
    'useWorkflowComparisonQuery',
    (v) => queries.useWorkflowComparisonQuery(v),
    'a',
    'b',
    '/workflows/{workflow_id}/compare',
    id('workflow_id'),
  ),
  query(
    'useWorkflowRevisionQuery',
    (v) => queries.useWorkflowRevisionQuery(v),
    { workflow_id: 'a', workflow_revision: 1 },
    { workflow_id: 'b', workflow_revision: 2 },
    '/workflows/{workflow_id}/revisions/{number}',
    { path: { workflow_id: 'a', number: 1 } },
  ),
  query(
    'useIncomingListQuery',
    (v) => queries.useIncomingListQuery(v),
    undefined,
    'waiting' as const,
    '/incoming',
    { query: { limit: 50 } },
  ),
  query(
    'useOrchestratorMessagesQuery',
    (v) => queries.useOrchestratorMessagesQuery(v),
    'a',
    'b',
    '/orchestrator/messages',
    { query: { limit: 30, time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone, q: 'a' } },
  ),
  query(
    'useOrchestratorMessageQuery',
    (v) => queries.useOrchestratorMessageQuery(v),
    'a',
    'b',
    '/orchestrator/messages/{message_id}',
    id('message_id'),
  ),
  query(
    'useUsageReviewQuery',
    (v) => queries.useUsageReviewQuery(v),
    'a',
    'b',
    '/usage/reviews/{review_id}',
    id('review_id'),
  ),
  query(
    'useDecisionListQuery',
    (v) => queries.useDecisionListQuery(v),
    { q: 'a' },
    { q: 'b' },
    '/decisions',
    { query: { limit: 50, q: 'a' } },
  ),
  query(
    'useDecisionQuery',
    (v) => queries.useDecisionQuery(v),
    'a',
    'b',
    '/decisions/{decision_id}',
    id('decision_id'),
  ),
  query(
    'useConceptQuery',
    (v) => queries.useConceptQuery(v),
    'a',
    'b',
    '/projects/{project_id}/concept',
    id('project_id'),
  ),
  query('useAttributionQuery', (v) => queries.useAttributionQuery(v), range, later, '/usage/summary', {
    query: range,
  }),
]

/** A query that reads nothing while its value is `none`. With `some` it reads that many pages. */
function optional<T>(name: string, use: (value: () => T) => Read, none: T, some: T, pages = 1): Case {
  return {
    name,
    async check(movesFirst) {
      const { requests, stays, moves, changeAndInvalidate } = await setup(use, none, movesFirst)
      expect(requests).toEqual([])
      await changeAndInvalidate(some)
      expect(requests).toHaveLength(pages)
      expect(moves.status.value).toBe('success')
      expect(stays.status.value).toBe('pending')
      expect(stays.asyncStatus.value).toBe('idle')
      expect(stays.error.value).toBeNull()
    },
  }
}

type Id = string | null

// One of the two readers reads the shared entry again. Which one depends on the query, so both move.
describe.each([
  ['the last reader', false],
  ['the first reader', true],
])('when %s moves just before a refetch', (_, movesFirst) => {
  it.each(cases)('$name keeps the answer for the value of its key', ({ check }) => check(movesFirst))

  it.each([
    optional<Id>('useTaskQuery', (v) => queries.useTaskQuery(v), null, 'a'),
    optional<Id>('useSessionQuery', (v) => queries.useSessionQuery(v), null, 'a'),
    optional<Id>('useTaskSessionsQuery', (v) => queries.useTaskSessionsQuery(v, true), null, 'a'),
    optional<Id>('useReleaseQuery', (v) => queries.useReleaseQuery('p', v), null, '1'),
    optional<string[] | null>(
      'useReleasesOnDayQuery (projects)',
      (v) => queries.useReleasesOnDayQuery(v, inUtc),
      null,
      ['a'],
      2,
    ),
    optional<typeof inUtc | null>(
      'useReleasesOnDayQuery (day)',
      (v) => queries.useReleasesOnDayQuery(['a'], v),
      null,
      inUtc,
      2,
    ),
    optional<Id>('useProjectQuery', (v) => queries.useProjectQuery(v), null, 'a'),
    optional<Id>('useRunnerQuery', (v) => queries.useRunnerQuery(v), null, 'a'),
    optional<Id>('useRunnerMetricsQuery', (v) => queries.useRunnerMetricsQuery(v, '24h'), null, 'a'),
    optional<Id>('useSignInQuery', (v) => queries.useSignInQuery('r', v), null, '1'),
    optional<Id>('useBoardQuery', (v) => queries.useBoardQuery(v), null, 'a'),
    optional<Id>('useWorkflowQuery', (v) => queries.useWorkflowQuery(v), null, 'a'),
    optional('useWorkflowRevisionQuery', (v) => queries.useWorkflowRevisionQuery(v), null, {
      workflow_id: 'a',
      workflow_revision: 1,
    } as { workflow_id: string; workflow_revision: number } | null),
    optional<Id>('useOrchestratorMessageQuery', (v) => queries.useOrchestratorMessageQuery(v), null, 'a'),
    optional<Id>('useConceptQuery', (v) => queries.useConceptQuery(v), null, 'a'),
    optional(
      'useAttributionQuery',
      (v) => queries.useAttributionQuery(v),
      null,
      range as typeof range | null,
    ),
  ])('$name asks nothing for the entry without an ID', ({ check }) => check(movesFirst))
})
