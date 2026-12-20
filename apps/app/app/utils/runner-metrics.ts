// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/** The ranges of the metrics chart, in the order of the select. The first one the server answers is `24h`. */
export const metricsRanges = ['1h', '24h', '7d', '30d', '365d'] as const
export type MetricsRange = (typeof metricsRanges)[number]
export const defaultMetricsRange: MetricsRange = '24h'

const GIB = 1024 ** 3

/** The latest sample of a runner as the numbers the line shows. A value the runner did not read is `null`. */
export interface MetricsLineView {
  cpuPercent: number | null
  memoryUsedGb: number | null
  memoryTotalGb: number | null
  diskUsedGb: number | null
  diskTotalGb: number | null
  uptimeSeconds: number | null
}

const gb = (bytes: number | null | undefined) => (bytes === null || bytes === undefined ? null : bytes / GIB)

/** The view of the latest sample, or `null` when the runner has none: nothing shows for it. */
export function metricsLineView(
  metrics: Schemas['RunnerMetrics'] | null | undefined,
): MetricsLineView | null {
  if (!metrics) return null
  return {
    cpuPercent: metrics.cpu_percent,
    memoryUsedGb: gb(metrics.memory_used_bytes),
    memoryTotalGb: gb(metrics.memory_total_bytes),
    diskUsedGb: gb(metrics.disk_used_bytes),
    diskTotalGb: gb(metrics.disk_total_bytes),
    uptimeSeconds: metrics.uptime_seconds,
  }
}

/** One point of a line: the start of the bucket in milliseconds and the value. */
export interface ChartPoint {
  x: number
  y: number
}

export interface MetricsChartView {
  cpu: ChartPoint[]
  /** Used memory in gigabytes. */
  memory: ChartPoint[]
  /** Used disk in gigabytes. */
  disk: ChartPoint[]
  /** The largest total of the series, in gigabytes, or `null`: the top of the axis. */
  memoryTotalGb: number | null
  diskTotalGb: number | null
  /** True when no line has a point, so the dialog shows the empty state. */
  empty: boolean
}

function line(
  points: Schemas['RunnerMetricsPoint'][],
  pick: (p: Schemas['RunnerMetricsPoint']) => number | null,
  scale = 1,
): ChartPoint[] {
  const out: ChartPoint[] = []
  for (const p of points) {
    const value = pick(p)
    if (value === null) continue
    out.push({ x: new Date(p.at).getTime(), y: value / scale })
  }
  return out
}

function largest(values: (number | null)[]): number | null {
  const found = values.filter((v): v is number => v !== null)
  return found.length > 0 ? Math.max(...found) / GIB : null
}

/** The lines of the charts from the buckets of the server. A bucket without a value leaves a gap, never a 0. */
export function metricsChartView(
  series: Schemas['RunnerMetricsSeries'] | null | undefined,
): MetricsChartView {
  const points = series?.points ?? []
  const cpu = line(points, (p) => p.cpu_percent)
  const memory = line(points, (p) => p.memory_used_bytes, GIB)
  const disk = line(points, (p) => p.disk_used_bytes, GIB)
  return {
    cpu,
    memory,
    disk,
    memoryTotalGb: largest(points.map((p) => p.memory_total_bytes)),
    diskTotalGb: largest(points.map((p) => p.disk_total_bytes)),
    empty: cpu.length === 0 && memory.length === 0 && disk.length === 0,
  }
}

/** Whether a text is one of the ranges of the select. */
export function isMetricsRange(value: string): value is MetricsRange {
  return (metricsRanges as readonly string[]).includes(value)
}
