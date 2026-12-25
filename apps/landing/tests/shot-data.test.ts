// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  activityReading,
  activityToday,
  now,
  resourceActivity,
  runners,
  sessions,
  taskActivity,
  usageSeries,
} from '../scripts/shot-data'

// The pictures show invented data. It has to be true to the product: these are the rules of the
// documentation about usage, and views of one page have to agree with each other.

const range = 'from=2026-12-12T12%3A00%3A00.000Z&to=2026-12-19T12%3A00%3A00.000Z&bucket=6h'
const series = (group: string) =>
  usageSeries(new URL(`http://mock/v1/usage/series?${range}${group ? `&group_by=${group}` : ''}`))

const fields = [
  'input_tokens',
  'output_tokens',
  'cache_read_tokens',
  'cache_creation_tokens',
  'cost_usd',
  'requests',
  'costed_requests',
  'estimated_requests',
  'runs',
] as const

describe('the usage of the pictures', () => {
  it('has a reported cost for Claude Code and an estimate for Codex and Antigravity', () => {
    const points = series('agent_type').points
    for (const program of ['claude', 'codex', 'antigravity']) {
      const own = points.filter((point) => point.key === program)
      expect(own.length, program).toBeGreaterThan(0)
      for (const point of own) {
        expect(point.cost_usd, program).toBeGreaterThan(0)
        expect(point.costed_requests, program).toBe(point.requests)
        expect(point.estimated_requests, program).toBe(program === 'claude' ? 0 : point.requests)
      }
    }
  })

  it('has no tokens for OpenCode', () => {
    expect(series('agent_type').points.filter((point) => point.key === 'opencode')).toEqual([])
  })

  it('has line counts for every merged task, and less tokens in them than in all the work', () => {
    for (const group of ['', 'project']) {
      const answer = series(group)
      const total = answer.merged_changes
      expect(total.tasks, group).toBe(answer.merged_pull_requests)
      expect(total.tokens, group).toBeLessThan(
        answer.totals.input_tokens +
          answer.totals.output_tokens +
          answer.totals.cache_read_tokens +
          answer.totals.cache_creation_tokens,
      )
      for (const field of ['tasks', 'lines_added', 'lines_removed', 'tokens'] as const) {
        const sum = answer.points.reduce((value, point) => value + point.merged_changes![field], 0)
        expect(sum, `${group} ${field}`).toBe(total[field])
      }
    }
    expect(series('model').points.every((point) => point.merged_changes === null)).toBe(true)
  })

  it('adds up to the same totals by model, project, account and step', () => {
    const totals = series('').totals
    for (const group of ['', 'model', 'project', 'account', 'step', 'agent_type']) {
      const answer = series(group)
      for (const field of fields) {
        const sum = answer.points.reduce((value, point) => value + point[field], 0)
        expect(sum, `${group} ${field}`).toBeCloseTo(totals[field], 6)
        expect(answer.totals[field], `${group} ${field}`).toBeCloseTo(totals[field], 6)
      }
    }
  })
})

describe('the numbers of the pictures', () => {
  it('agree on the running tasks and on the slots in use', () => {
    const running = sessions.filter((session) => !session.ended)
    expect(running).toHaveLength(activityToday.running)
    for (const runner of runners) {
      expect(running.filter((s) => s.runner_id === runner.id)).toHaveLength(runner.live_runs)
    }
  })

  it('agree between today and the last stretch of the chart of open tasks', () => {
    const points = taskActivity(new URL(`http://mock/v1/activity/tasks?${range}`)).points
    const last = points.filter((point) => point.start === points.at(-1)!.start)
    const of = (kind: string) =>
      last.filter((point) => point.kind === kind).reduce((sum, point) => sum + point.average, 0)
    const { waiting, running, open } = activityToday
    expect(of('running')).toBe(running)
    for (const kind of ['runner', 'limit', 'dependency', 'person', 'orchestrator', 'other'] as const) {
      expect(of(kind), kind).toBe(waiting[kind])
    }
    expect(open).toBe(running + waiting.total)
  })
})

// The sentences above the chart of open tasks are what the server would say about it.
describe('what holds the work up in the pictures', () => {
  const url = (path: string) => new URL(`http://mock/v1/${path}?${range}`)
  const slots = runners.flatMap((runner) => runner.capacity).reduce((sum, item) => sum + item.slots, 0)
  const points = taskActivity(url('activity/tasks')).points
  const stretches = [...new Set(points.map((point) => point.start))].map((start) => {
    const of = (kind: string) => points.find((point) => point.start === start && point.kind === kind)!.average
    return {
      of,
      seconds: (Math.min(Date.parse(start) + 6 * 3_600_000, now.getTime()) - Date.parse(start)) / 1000,
    }
  })
  const recorded = stretches.reduce((sum, s) => sum + s.seconds, 0)
  const held = (kind: string) => stretches.reduce((sum, s) => sum + s.of(kind) * s.seconds, 0)
  const all = ['runner', 'limit', 'dependency', 'person'].reduce((sum, kind) => sum + held(kind), 0)
  const findings = activityReading(url('activity/reading')).findings

  it('never runs more tasks than there are slots, and waits for a runner only when all are taken', () => {
    for (const { of } of stretches) {
      expect(of('running')).toBeLessThanOrEqual(slots)
      if (of('runner') > 0) expect(of('running')).toBe(slots)
    }
    expect(activityToday.running).toBe(slots)
    for (const point of resourceActivity(url('activity/resources')).runners) {
      const runner = runners.find((on) => on.id === point.runner_id)!
      expect(runner.live_runs).toBe(point.points[0]!.slots)
    }
  })

  it('says how long all slots were taken', () => {
    const full = stretches.filter((s) => s.of('running') === slots).reduce((sum, s) => sum + s.seconds, 0)
    expect(full / recorded).toBeGreaterThanOrEqual(0.5)
    expect(findings.find((f) => f.key === 'slots_full_host_busy')!.full_share).toBeCloseTo(full / recorded, 6)
  })

  it('says how long the tasks waited for you', () => {
    const finding = findings.find((f) => f.key === 'person')!
    expect(finding.held_seconds).toBeCloseTo(held('person'), 6)
    expect(finding.share).toBeCloseTo(held('person') / all, 6)
  })

  it('has waits for a runner long enough for the chart', () => {
    const { waits } = taskActivity(url('activity/tasks'))
    const { count, median_seconds, slowest_tenth_seconds } = waits.runner
    // No mean is below half the median or far above the slowest tenth.
    expect(count * slowest_tenth_seconds!).toBeGreaterThanOrEqual(held('runner'))
    expect(count * median_seconds!).toBeGreaterThanOrEqual(held('runner') / 2)
  })

  // The thresholds of internal/activity/reading.go.
  it('leaves out no sentence the server would say', () => {
    expect(held('person') / all).toBeGreaterThanOrEqual(0.4)
    expect(held('limit') / all).toBeLessThan(0.2)
    expect(held('dependency') / all).toBeLessThan(0.3)
    expect(findings.map((f) => f.key)).toEqual(['person', 'slots_full_host_busy'])
  })
})
