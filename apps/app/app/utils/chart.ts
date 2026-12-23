// SPDX-License-Identifier: Elastic-2.0

/** One point of a line: the start of the bucket in milliseconds and the value. */
export interface ChartPoint {
  x: number
  y: number
}

/**
 * The height and the margins of the drawing of a chart. One unit is one pixel: a chart passes the measured
 * width of its drawing, so its text keeps its size at every width. `bottom` holds two lines of text.
 */
export const chartBox = { height: 184, left: 64, right: 8, top: 8, bottom: 40 } as const

/** Room for one label of the time axis, at least as wide as a date or a time alone. */
const tickWidth = 58

const plotWidthOf = (width: number) => Math.max(1, width - chartBox.left - chartBox.right)

/**
 * Places the labels of the time axis. Each one is centered on its `x`, which moves so that the label stays
 * inside the plot. When three labels would touch, the middle one is dropped.
 */
export function placeTicks<T extends { x: number }>(ticks: readonly T[], width: number): T[] {
  const min = chartBox.left + tickWidth / 2
  const max = chartBox.left + plotWidthOf(width) - tickWidth / 2
  const placed = ticks.map((t) => ({ ...t, x: Math.min(max, Math.max(min, t.x)) }))
  const [first, middle, last] = placed
  if (first && middle && last && (middle.x - first.x < tickWidth || last.x - middle.x < tickWidth))
    return [first, last]
  return placed
}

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
  width: number,
): ChartGeometry {
  const { height, left, top: padTop, bottom } = chartBox
  const plotWidth = plotWidthOf(width)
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
  return { path, yMax, yTicks, xTicks: placeTicks(xTicks, width) }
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
  /** The `d` of the step line over the bars, empty without a value. */
  linePath: string
  /** The height of the last value of the line, `null` without one. */
  lineY: number | null
}

const round = (n: number) => Math.round(n * 10) / 10
const plotHeight = chartBox.height - chartBox.top - chartBox.bottom

/**
 * The center of a bucket in the drawing. Bars and lines take it, so that graphs with the same buckets put
 * a bucket at the same x.
 */
export function bucketCenter(index: number, count: number, width: number): number {
  const slot = plotWidthOf(width) / Math.max(1, count)
  return round(chartBox.left + slot * index + slot / 2)
}

/** The bucket under an x of the drawing, `null` without buckets. */
export function bucketAt(x: number, count: number, width: number): number | null {
  if (count === 0) return null
  const slot = plotWidthOf(width) / count
  return Math.min(count - 1, Math.max(0, Math.floor((x - chartBox.left) / slot)))
}

/**
 * A line through the centers of the buckets on an axis from 0 to `top`. An unknown value is a gap, and a
 * value without a neighbor draws as a dot.
 */
export function bucketLine(values: readonly (number | null)[], top: number, width: number): string {
  const parts: string[][] = []
  let part: string[] | null = null
  values.forEach((value, index) => {
    if (value === null) {
      part = null
      return
    }
    if (!part) parts.push((part = []))
    const y = round(chartBox.top + plotHeight - (value / top) * plotHeight)
    part.push(`${bucketCenter(index, values.length, width)} ${y}`)
  })
  return parts
    .map((dots) => (dots.length === 1 ? `M${dots[0]} L${dots[0]}` : `M${dots.join(' L')}`))
    .join(' ')
}

/**
 * The bars of a stacked chart: for each bucket one rectangle per series that has a value, from the
 * bottom up in the order of `series`. `top` is a fixed top of the axis or `null` to fit the data. A
 * bucket is one slot of the same width, so a gap in time shows as the slots the buckets are in. `line`
 * has one value per bucket to draw as steps over the bars, `null` where none is known; the axis reaches
 * at least to them.
 */
export function stackedBars(
  buckets: StackBucket[],
  series: readonly string[],
  top: number | null,
  width: number,
  line: readonly (number | null)[] = [],
): StackedBars {
  const { left, top: padTop } = chartBox
  const plotWidth = plotWidthOf(width)
  const totals = buckets.map((b) => series.reduce((sum, key) => sum + Math.max(0, b.values[key] ?? 0), 0))
  const largest = Math.max(0, ...line.map((v) => v ?? 0), ...totals)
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
  const picks =
    buckets.length === 0 ? [] : [...new Set([0, Math.floor((buckets.length - 1) / 2), buckets.length - 1])]
  const xTicks = placeTicks(
    picks.map((i) => ({ x: bucketCenter(i, buckets.length, width), at: at(i).at })),
    width,
  )
  const height = (v: number) => round(padTop + plotHeight - (v / yMax) * plotHeight)
  let linePath = ''
  let lineY: number | null = null
  let joined = false
  buckets.forEach((_, index) => {
    const value = line[index]
    if (value === null || value === undefined) {
      joined = false
      return
    }
    lineY = height(value)
    const start = round(left + slot * index)
    linePath += `${joined ? ' L' : ' M'}${start} ${lineY} L${round(left + slot * (index + 1))} ${lineY}`
    joined = true
  })
  return { rects, yMax, yTicks, xTicks, barWidth, linePath: linePath.trim(), lineY }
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
