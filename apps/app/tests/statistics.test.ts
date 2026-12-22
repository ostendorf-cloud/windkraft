// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  isStatisticsMetric,
  statisticsBackQuery,
  statisticsGroup,
  statisticsTasksQuery,
} from '../app/utils/statistics'
import { activityView } from '../app/utils/activity'

describe('statistics', () => {
  it('reads the view and the split from the address', () => {
    expect(activityView('results')).toBe('results')
    expect(activityView('nothing')).toBe('runs')
    expect(activityView(null)).toBe('runs')
    expect(statisticsGroup('model')).toBe('model')
    expect(statisticsGroup('runner')).toBe('step')
    expect(isStatisticsMetric('check_repeated')).toBe(true)
    expect(isStatisticsMetric('toString')).toBe(false)
  })

  it('keeps period, filters and split on the way to the tasks and back', () => {
    const page = { view: 'results', range: '7d', account: 'team', split: 'model', by: 'account' }
    const list = statisticsTasksQuery(page, { metric: 'returned', key: '@none', reason: undefined })
    expect(list).toEqual({ range: '7d', account: 'team', split: 'model', metric: 'returned', key: '@none' })
    expect(statisticsBackQuery(list)).toEqual({
      range: '7d',
      account: 'team',
      split: 'model',
      view: 'results',
    })
  })
})
