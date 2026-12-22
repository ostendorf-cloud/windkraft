// SPDX-License-Identifier: Elastic-2.0

/** One point of a line: the start of the bucket in milliseconds and the value. */
export interface ChartPoint {
  x: number
  y: number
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

/** A bucket of a stacked bar chart: its start in milliseconds and one value for each series. */
export interface StackBucket {
  at: number
  values: Record<string, number>
}

export interface StackRect {
  bucket: number
  series: string
  x: number
  y: number
  width: number
  height: number
}

export interface StackedBars {
  rects: StackRect[]
  yMax: number
  yTicks: { y: number; value: number }[]
  /** At most three labels of the x axis, at the first, the middle and the last bucket. */
  xTicks: { x: number; at: number }[]
  /** The width of one bar. */
  barWidth: number
  /** The height of the line in the drawing, `null` without one. */
  lineY: number | null
}

/**
 * The bars of a stacked chart: for each bucket one rectangle per series that has a value, from the
 * bottom up in the order of `series`. `top` is a fixed top of the axis or `null` to fit the data. A
 * bucket is one slot of the same width, so a gap in time shows as the slots the buckets are in. `line`
 * is a value to draw across the chart, or `null`; the axis reaches at least to it.
 */
export function stackedBars(
  buckets: StackBucket[],
  series: readonly string[],
  top: number | null,
  line: number | null = null,
): StackedBars {
  const { width, height, left, right, top: padTop, bottom } = chartBox
  const plotWidth = width - left - right
  const plotHeight = height - padTop - bottom
  const round = (n: number) => Math.round(n * 10) / 10
  const totals = buckets.map((b) => series.reduce((sum, key) => sum + Math.max(0, b.values[key] ?? 0), 0))
  const largest = Math.max(0, line ?? 0, ...totals)
  const yMax = top !== null && top > 0 ? Math.max(top, largest) : largest > 0 ? largest * 1.1 : 1
  const slot = buckets.length > 0 ? plotWidth / buckets.length : plotWidth
  const barWidth = round(Math.max(1, slot * 0.8))
  const rects: StackRect[] = []
  buckets.forEach((bucket, index) => {
    const x = round(left + slot * index + (slot - barWidth) / 2)
    let filled = 0
    for (const key of series) {
      const value = Math.max(0, bucket.values[key] ?? 0)
      if (value === 0) continue
      const h = (value / yMax) * plotHeight
      filled += h
      rects.push({
        bucket: index,
        series: key,
        x,
        y: round(padTop + plotHeight - filled),
        width: barWidth,
        height: round(h),
      })
    }
  })
  const yTicks = [0, 0.5, 1].map((f) => ({
    y: round(padTop + plotHeight - f * plotHeight),
    value: yMax * f,
  }))
  const at = (i: number) => buckets[i]!
  const center = (i: number) => round(left + slot * i + slot / 2)
  const picks =
    buckets.length === 0 ? [] : [...new Set([0, Math.floor((buckets.length - 1) / 2), buckets.length - 1])]
  const xTicks = picks.map((i) => ({ x: center(i), at: at(i).at }))
  const lineY = line === null ? null : round(padTop + plotHeight - (line / yMax) * plotHeight)
  return { rects, yMax, yTicks, xTicks, barWidth, lineY }
}

/** One item of a bar list: a key and a value. */
export interface ShareItem {
  key: string
  value: number
}

export interface ShareBar {
  key: string
  /** The width in percent of the drawing, 0 to 100. */
  width: number
  /** The share of the sum of all items, in percent. */
  share: number
}

/**
 * The bars of a list of shares: the width of a bar is its value against the largest value, so the first
 * of a sorted list fills the track. `share` is the part of the sum, in percent, for the label.
 */
export function shareBars(items: ShareItem[]): { bars: ShareBar[]; ticks: number[] } {
  const largest = Math.max(0, ...items.map((i) => i.value))
  const sum = items.reduce((total, i) => total + Math.max(0, i.value), 0)
  const pct = (n: number) => Math.round(n * 10) / 10
  return {
    bars: items.map((item) => ({
      key: item.key,
      width: largest > 0 ? pct((Math.max(0, item.value) / largest) * 100) : 0,
      share: sum > 0 ? pct((Math.max(0, item.value) / sum) * 100) : 0,
    })),
    ticks: [0, 50, 100],
  }
}

export interface Segment {
  key: string
  /** The start and the width in percent of the whole bar. */
  x: number
  width: number
}

/** The segments of one bar split by value, from the left, so that they fill 100 percent when any value is above 0. */
export function segments(items: ShareItem[]): Segment[] {
  const sum = items.reduce((total, i) => total + Math.max(0, i.value), 0)
  let x = 0
  return items
    .filter((i) => i.value > 0)
    .map((item) => {
      const width = sum > 0 ? (item.value / sum) * 100 : 0
      const segment = { key: item.key, x: Math.round(x * 10) / 10, width: Math.round(width * 10) / 10 }
      x += width
      return segment
    })
}
