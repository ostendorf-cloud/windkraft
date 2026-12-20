// SPDX-License-Identifier: Elastic-2.0

import { ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import { isMetricsRange, metricsChartView, metricsLineView } from '../app/utils/runner-metrics'
import { useFormat } from '../app/composables/useFormat'

const GIB = 1024 ** 3

const latest: Schemas['RunnerMetrics'] = {
  sampled_at: '2026-12-20T12:00:00Z',
  cpu_percent: 12.5,
  memory_used_bytes: 3 * GIB,
  memory_total_bytes: 16 * GIB,
  disk_used_bytes: 40 * GIB,
  disk_total_bytes: 200 * GIB,
  uptime_seconds: 3 * 86400 + 100,
}

const point = (
  at: string,
  over: Partial<Schemas['RunnerMetricsPoint']> = {},
): Schemas['RunnerMetricsPoint'] => ({
  at,
  cpu_percent: null,
  memory_used_bytes: null,
  memory_total_bytes: null,
  disk_used_bytes: null,
  disk_total_bytes: null,
  uptime_seconds: null,
  ...over,
})

describe('metricsLineView', () => {
  it('shows nothing for a runner without a sample', () => {
    expect(metricsLineView(null)).toBeNull()
    expect(metricsLineView(undefined)).toBeNull()
  })

  it('turns bytes into gigabytes and keeps what the runner could not read as null', () => {
    expect(metricsLineView(latest)).toEqual({
      cpuPercent: 12.5,
      memoryUsedGb: 3,
      memoryTotalGb: 16,
      diskUsedGb: 40,
      diskTotalGb: 200,
      uptimeSeconds: 3 * 86400 + 100,
    })
    expect(metricsLineView({ ...latest, disk_used_bytes: null, disk_total_bytes: null })).toMatchObject({
      diskUsedGb: null,
      diskTotalGb: null,
    })
  })
})

describe('metricsChartView', () => {
  it('is empty without points', () => {
    expect(metricsChartView(null).empty).toBe(true)
    expect(metricsChartView({ range: '24h', bucket_seconds: 600, points: [] }).empty).toBe(true)
  })

  it('leaves a gap for a missing value, never a zero', () => {
    const view = metricsChartView({
      range: '1h',
      bucket_seconds: 60,
      points: [
        point('2026-12-20T11:00:00Z', {
          cpu_percent: 10,
          memory_used_bytes: 2 * GIB,
          memory_total_bytes: 8 * GIB,
        }),
        point('2026-12-20T11:01:00Z', { disk_used_bytes: 5 * GIB, disk_total_bytes: 100 * GIB }),
        point('2026-12-20T11:02:00Z', { cpu_percent: 0, memory_total_bytes: 16 * GIB }),
      ],
    })
    expect(view.empty).toBe(false)
    expect(view.cpu).toEqual([
      { x: Date.parse('2026-12-20T11:00:00Z'), y: 10 },
      { x: Date.parse('2026-12-20T11:02:00Z'), y: 0 },
    ])
    expect(view.memory).toEqual([{ x: Date.parse('2026-12-20T11:00:00Z'), y: 2 }])
    expect(view.disk).toEqual([{ x: Date.parse('2026-12-20T11:01:00Z'), y: 5 }])
    expect(view.memoryTotalGb).toBe(16)
    expect(view.diskTotalGb).toBe(100)
  })

  it('has no axis top when no sample carried a total', () => {
    const view = metricsChartView({
      range: '1h',
      bucket_seconds: 60,
      points: [point('2026-12-20T11:00:00Z', { cpu_percent: 1 })],
    })
    expect(view.memoryTotalGb).toBeNull()
    expect(view.diskTotalGb).toBeNull()
  })
})

describe('isMetricsRange', () => {
  it('knows the five ranges of the server', () => {
    for (const value of ['1h', '24h', '7d', '30d', '365d']) expect(isMetricsRange(value)).toBe(true)
    expect(isMetricsRange('2h')).toBe(false)
  })
})

describe('useFormat for the metrics', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('names a duration in its largest whole unit', () => {
    vi.stubGlobal('useI18n', () => ({ locale: ref('en-US') }))
    const { duration, gigabytes, percent } = useFormat()
    expect(duration(3 * 86400 + 100)).toBe('3d')
    expect(duration(2 * 3600 + 5)).toBe('2h')
    expect(duration(90)).toBe('1m')
    expect(duration(5)).toBe('5s')
    expect(gigabytes(3.14)).toBe('3.1 GB')
    expect(gigabytes(40)).toBe('40 GB')
    expect(percent(12.5)).toBe('13%')
  })
})
