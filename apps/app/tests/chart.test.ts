// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  bucketAt,
  bucketCenter,
  bucketLine,
  chartBox,
  chartGeometry,
  placeTicks,
  segments,
  shareBars,
  stackedBars,
} from '../app/utils/chart'

const width = 600

describe('stackedBars', () => {
  const series = ['a', 'b']

  it('stacks the series from the bottom in the given order', () => {
    const bars = stackedBars(
      [
        { at: 0, values: { a: 10, b: 30 } },
        { at: 1, values: { a: 20 } },
      ],
      series,
      null,
      width,
    )
    const bottom = chartBox.height - chartBox.bottom
    const [a0, b0, a1] = bars.rects
    expect(bars.rects).toHaveLength(3)
    expect(a0).toMatchObject({ bucket: 0, series: 'a' })
    expect(a0!.y + a0!.height).toBeCloseTo(bottom, 0)
    expect(b0!.y + b0!.height).toBeCloseTo(a0!.y, 0)
    // The bucket with 40 is the tallest and takes 1 / 1.1 of the plot.
    const plot = chartBox.height - chartBox.top - chartBox.bottom
    expect(a0!.height + b0!.height).toBeCloseTo(plot / 1.1, 0)
    expect(a1!.height).toBeCloseTo(((20 / 40) * plot) / 1.1, 0)
    expect(bars.yMax).toBeCloseTo(44)
  })

  it('draws no rectangle for a series with no value and keeps the slots', () => {
    const bars = stackedBars(
      [
        { at: 0, values: {} },
        { at: 1, values: { a: 5 } },
      ],
      series,
      null,
      width,
    )
    expect(bars.rects).toHaveLength(1)
    expect(bars.rects[0]!.bucket).toBe(1)
    expect(bars.rects[0]!.x).toBeGreaterThan((width + chartBox.left) / 2 - 1)
  })

  it('keeps the fixed top when the data is lower and grows when it is higher', () => {
    expect(stackedBars([{ at: 0, values: { a: 5 } }], series, 100, width).yMax).toBe(100)
    expect(stackedBars([{ at: 0, values: { a: 500 } }], series, 100, width).yMax).toBe(500)
  })

  it('has ticks at the first, the middle and the last bucket and none without buckets', () => {
    const many = Array.from({ length: 5 }, (_, i) => ({ at: i * 1000, values: { a: 1 } }))
    expect(stackedBars(many, series, null, width).xTicks.map((t) => t.at)).toEqual([0, 2000, 4000])
    const empty = stackedBars([], series, null, width)
    expect(empty.rects).toEqual([])
    expect(empty.xTicks).toEqual([])
    expect(empty.yMax).toBe(1)
  })

  it('treats a negative value as zero', () => {
    expect(stackedBars([{ at: 0, values: { a: -5 } }], series, null, width).rects).toEqual([])
  })
})

describe('shareBars', () => {
  it('sizes the bars against the largest and gives the share of the sum', () => {
    const { bars, ticks } = shareBars([
      { key: 'a', value: 300 },
      { key: 'b', value: 100 },
    ])
    expect(bars).toEqual([
      { key: 'a', width: 100, share: 75 },
      { key: 'b', width: 33.3, share: 25 },
    ])
    expect(ticks).toEqual([0, 50, 100])
  })

  it('gives zero for nothing', () => {
    expect(shareBars([{ key: 'a', value: 0 }]).bars).toEqual([{ key: 'a', width: 0, share: 0 }])
    expect(shareBars([]).bars).toEqual([])
  })
})

describe('segments', () => {
  it('fills the bar from the left and skips an empty item', () => {
    expect(
      segments([
        { key: 'a', value: 1 },
        { key: 'b', value: 0 },
        { key: 'c', value: 3 },
      ]),
    ).toEqual([
      { key: 'a', x: 0, width: 25 },
      { key: 'c', x: 25, width: 75 },
    ])
    expect(segments([{ key: 'a', value: 0 }])).toEqual([])
  })
})

describe('a line across the stacked bars', () => {
  const buckets = [{ at: 0, values: { a: 2 } }]

  it('reaches into the axis when it is above the bars', () => {
    const bars = stackedBars(buckets, ['a'], null, width, [6])
    expect(bars.yMax).toBeGreaterThanOrEqual(6)
    expect(bars.lineY).not.toBeNull()
    expect(bars.lineY!).toBeLessThan(bars.rects[0]!.y)
    expect(bars.lineY!).toBeGreaterThanOrEqual(chartBox.top)
  })

  it('is absent without a value', () => {
    expect(stackedBars(buckets, ['a'], null, width).lineY).toBeNull()
  })
})

describe('graphs with the same buckets', () => {
  const buckets = [0, 1, 2, 3].map((at) => ({ at, values: { a: 1 } }))

  it('put the bar, the line and the marker of a bucket at the same x', () => {
    const bars = stackedBars(buckets, ['a'], null, width)
    const line = bucketLine([1, 1, 1, 1], 2, width)
    bars.rects.forEach((rect, i) => {
      expect(rect.x + rect.width / 2).toBeCloseTo(bucketCenter(i, 4, width), 0)
      expect(line).toContain(`${bucketCenter(i, 4, width)} `)
      expect(bucketAt(bucketCenter(i, 4, width), 4, width)).toBe(i)
    })
  })

  it('keeps a bucket inside the range', () => {
    expect(bucketAt(0, 4, width)).toBe(0)
    expect(bucketAt(width, 4, width)).toBe(3)
    expect(bucketAt(100, 0, width)).toBeNull()
  })

  it('leaves a gap for an unknown value and draws a lonely value as a dot', () => {
    const line = bucketLine([1, 1, null, 2], 2, width)
    expect(line.match(/M/g)).toHaveLength(2)
    const x = bucketCenter(3, 4, width)
    expect(line).toContain(`M${x} 8 L${x} 8`)
  })

  it('steps over the known values only', () => {
    const bars = stackedBars(buckets, ['a'], 4, width, [2, 2, null, 4])
    expect(bars.linePath.match(/M/g)).toHaveLength(2)
  })
})

describe('graphs at the measured width of their card', () => {
  const buckets = [0, 1, 2, 3, 4, 5].map((at) => ({ at, values: { a: 1 } }))

  it.each([278, 1070])('put bar, line, marker and pointer at the same x at %i px', (measured) => {
    const bars = stackedBars(buckets, ['a'], null, measured)
    const line = bucketLine([1, 1, 1, 1, 1, 1], 2, measured)
    bars.rects.forEach((rect, i) => {
      const center = bucketCenter(i, 6, measured)
      expect(rect.x + rect.width / 2).toBeCloseTo(center, 0)
      expect(line).toContain(`${center} `)
      expect(bucketAt(center, 6, measured)).toBe(i)
    })
    const slot = (measured - chartBox.left - chartBox.right) / 6
    expect(bucketCenter(5, 6, measured)).toBeCloseTo(measured - chartBox.right - slot / 2, 0)
    const drawn = chartGeometry(
      [
        { x: 0, y: 1 },
        { x: 1, y: 1 },
      ],
      1,
      60,
      measured,
    )
    expect(drawn.path).toContain(`L${measured - chartBox.right} `)
  })
})

describe('placeTicks', () => {
  const half = 58 / 2
  const ticksAt = (measured: number) => {
    const plot = measured - chartBox.left - chartBox.right
    return [0, 0.5, 1].map((f) => ({ x: chartBox.left + plot * f, at: f }))
  }

  it.each([
    [278, [0, 0.5, 1]],
    [238, [0, 1]],
  ])('keeps the labels that have room at %i px, inside the plot', (measured, kept) => {
    const placed = placeTicks(ticksAt(measured), measured)
    expect(placed.map((t) => t.at)).toEqual(kept)
    for (const tick of placed) {
      expect(tick.x - half).toBeGreaterThanOrEqual(chartBox.left)
      expect(tick.x + half).toBeLessThanOrEqual(measured - chartBox.right)
    }
  })

  it('copes with one label and with none', () => {
    expect(placeTicks([{ x: 0 }], 278)).toEqual([{ x: chartBox.left + half }])
    expect(placeTicks([], 278)).toEqual([])
  })
})
