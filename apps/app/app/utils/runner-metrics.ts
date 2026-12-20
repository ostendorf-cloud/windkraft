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

/** The size of the drawing of a chart, in the units of its `viewBox`. */
export const chartBox = { width: 600, height: 168, left: 64, right: 8, top: 8, bottom: 24 } as const

export interface ChartGeometry {
  /** The `d` of the line. A gap of more than two buckets starts a new part, so a pause shows as a gap. */
  path: string
  /** The top of the y axis. */
  yMax: number
  yTicks: { y: number; value: number }[]
  xTicks: { x: number; at: number }[]
}

/**
 * Turns the points of a line into the drawing: the path and the ticks of both axes. The app draws the
 * charts itself as SVG, because a chart library writes a `<style>` element and the policy of the app
 * (`style-src 'self'`) forbids it. `top` is the fixed top of the axis, or `null` to take the largest value.
 */
export function chartGeometry(
  points: ChartPoint[],
  top: number | null,
  bucketSeconds: number,
): ChartGeometry {
  const { width, height, left, right, top: padTop, bottom } = chartBox
  const plotWidth = width - left - right
  const plotHeight = height - padTop - bottom
  const largest = points.reduce((max, p) => Math.max(max, p.y), 0)
  const yMax = top !== null && top > 0 ? Math.max(top, largest) : largest > 0 ? largest * 1.1 : 1
  const first = points[0]?.x ?? 0
  const last = points.at(-1)?.x ?? first
  const span = last - first
  const px = (x: number) => (span > 0 ? left + ((x - first) / span) * plotWidth : left + plotWidth / 2)
  const py = (y: number) => padTop + plotHeight - (y / yMax) * plotHeight
  const round = (n: number) => Math.round(n * 10) / 10

  // Split the line where a gap is wider than two buckets.
  const parts: ChartPoint[][] = []
  for (const p of points) {
    const part = parts.at(-1)
    const before = part?.at(-1)
    if (part && before && p.x - before.x <= bucketSeconds * 2000) part.push(p)
    else parts.push([p])
  }
  const path = parts
    .map((part) => {
      const dots = part.map((p) => `${round(px(p.x))} ${round(py(p.y))}`)
      // A part with one point draws as a dot: a line of no length with round ends.
      return part.length === 1 ? `M${dots[0]} L${dots[0]}` : `M${dots.join(' L')}`
    })
    .join(' ')
  const yTicks = [0, 0.5, 1].map((f) => ({ y: round(py(yMax * f)), value: yMax * f }))
  const xTicks =
    points.length === 0
      ? []
      : span > 0
        ? [0, 0.5, 1].map((f) => ({ x: round(px(first + span * f)), at: first + span * f }))
        : [{ x: round(px(first)), at: first }]
  return { path, yMax, yTicks, xTicks }
}
