// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { activityToday, runners, sessions, taskActivity, usageSeries } from '../scripts/shot-data'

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
  'runs',
] as const

describe('the usage of the pictures', () => {
  it('has a cost for Claude Code and for no other program', () => {
    const points = series('agent_type').points
    const claude = points.filter((point) => point.key === 'claude')
    expect(claude.reduce((sum, point) => sum + point.cost_usd, 0)).toBeGreaterThan(0)
    for (const point of points.filter((p) => p.key !== 'claude')) {
      expect([point.cost_usd, point.costed_requests]).toEqual([0, 0])
    }
    for (const program of ['codex', 'antigravity']) {
      expect(points.some((point) => point.key === program && point.input_tokens > 0)).toBe(true)
    }
  })

  it('has no tokens for OpenCode', () => {
    expect(series('agent_type').points.filter((point) => point.key === 'opencode')).toEqual([])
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
