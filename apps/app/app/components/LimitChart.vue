<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// What was left of one limit of each account over a linear time axis, drawn as plain SVG like the other
// charts. A line is horizontal while a value holds and a time without a value is a gap. A reset is a dashed
// mark up to 100 percent, even use a dashed line down to the reset. The legend shows the values at the
// marked time, and a table for screen readers has them all.
const props = defineProps<{
  name: string
  range: TimeSpan
  series: readonly {
    key: string
    label: string
    color: string
    spans: readonly LimitSpan[]
    resets: readonly { at: number; left: number }[]
    even: TimeSpan | null
  }[]
  chartLabel: string
  caption: string
}>()

const { t, locale } = useI18n()
const format = useFormat()
const box = chartBox
const width = useElementWidth(useTemplateRef<SVGSVGElement>('drawing'))

const grid = computed(() => timeGrid(props.range))
const marked = ref<number | null>(null)
const marker = useChartMarker(
  () => grid.value.centers,
  marked,
  (at) => (marked.value = at),
  width,
)
const focused = ref(false)

const plotHeight = box.height - box.top - box.bottom
const x = (at: number) => {
  const plotWidth = Math.max(1, width.value - box.left - box.right)
  return box.left + ((at - props.range.from) / (grid.value.end - props.range.from)) * plotWidth
}
const y = (left: number) => box.height - box.bottom - (left / 100) * plotHeight
const inside = (at: number) => at >= props.range.from && at <= grid.value.end

/** The part of the line of even use that the axis shows. */
function evenLine(even: TimeSpan | null) {
  if (!even) return null
  const from = Math.max(even.from, props.range.from)
  const to = Math.min(even.to, grid.value.end)
  if (from >= to) return null
  const left = (at: number) => (100 * (even.to - at)) / (even.to - even.from)
  return { x1: x(from), y1: y(left(from)), x2: x(to), y2: y(left(to)) }
}

const lines = computed(() =>
  props.series.map((s) => ({
    ...s,
    path: lineParts(s.spans)
      .map((part) => `M${part.map(([at, left]) => `${x(at)} ${y(left)}`).join(' L')}`)
      .join(' '),
    marks: s.resets.filter((r) => inside(r.at)).map((r) => ({ at: r.at, x: x(r.at), y: y(r.left) })),
    evenAt: evenLine(s.even),
  })),
)
const yTicks = [0, 50, 100].map((value) => ({ value, y: y(value) }))
const xTicks = computed(() =>
  placeTicks(
    [0, 0.5, 1].map((f) => {
      const at = props.range.from + (grid.value.end - props.range.from) * f
      return { at, x: x(at) }
    }),
    width.value,
  ),
)
const dayOnly = computed(() => props.range.to - props.range.from > 8 * 24 * 60 * 60 * 1000)
const timeLabel = (at: number) =>
  new Intl.DateTimeFormat(locale.value, { dateStyle: 'short', timeStyle: 'short', timeZone: 'UTC' }).format(
    new Date(at),
  )
const shown = (spans: readonly LimitSpan[], at: number) => {
  const value = valueAt(spans, at)
  return value === null ? t('activity.unknown') : format.percent(value)
}
const legendText = (s: (typeof props.series)[number]) =>
  marker.index.value === null
    ? s.label
    : `${s.label}: ${shown(s.spans, grid.value.centers[marker.index.value]!)}`
</script>

<template>
  <svg
    ref="drawing"
    :viewBox="`0 0 ${width} ${box.height}`"
    class="h-46 w-full touch-pan-y rounded-sm focus-visible:outline-2 focus-visible:outline-ring"
    role="group"
    :aria-label="chartLabel"
    tabindex="0"
    focusable="true"
    :data-testid="`${name}-chart`"
    @pointermove="marker.point"
    @pointerdown="marker.point"
    @keydown="marker.key"
    @focus="focused = true"
    @blur="focused = false"
  >
    <g class="text-xs">
      <template v-for="tick in yTicks" :key="tick.value">
        <line :x1="box.left" :x2="width - box.right" :y1="tick.y" :y2="tick.y" class="stroke-border" />
        <text :x="box.left - 6" :y="tick.y + 4" text-anchor="end" class="fill-muted-foreground">
          {{ format.percent(tick.value) }}
        </text>
      </template>
      <text
        v-for="tick in xTicks"
        :key="`x${tick.at}`"
        :x="tick.x"
        :y="box.height - box.bottom + 18"
        text-anchor="middle"
        class="fill-muted-foreground"
      >
        <tspan
          v-for="(part, n) in utcTickLines(locale, tick.at, dayOnly)"
          :key="n"
          :x="tick.x"
          :dy="n === 0 ? 0 : 14"
        >
          {{ part }}
        </tspan>
      </text>
    </g>
    <g v-for="line in lines" :key="line.key">
      <line
        v-if="line.evenAt"
        v-bind="line.evenAt"
        :stroke="line.color"
        stroke-width="1"
        stroke-dasharray="6 4"
        data-testid="limit-even"
      />
      <line
        v-for="mark in line.marks"
        :key="mark.at"
        :x1="mark.x"
        :x2="mark.x"
        :y1="mark.y"
        :y2="box.top"
        :stroke="line.color"
        stroke-width="1"
        stroke-dasharray="2 3"
        data-testid="limit-reset"
      />
      <path
        :d="line.path"
        fill="none"
        :stroke="line.color"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
        data-testid="limit-line"
      />
    </g>
    <line
      v-if="marker.index.value !== null"
      :x1="x(grid.centers[marker.index.value]!)"
      :x2="x(grid.centers[marker.index.value]!)"
      :y1="box.top"
      :y2="box.height - box.bottom"
      class="pointer-events-none stroke-foreground"
      :data-testid="`${name}-marker`"
    />
  </svg>
  <p v-if="marker.index.value !== null" class="text-sm font-medium tabular-nums">
    {{ timeLabel(grid.centers[marker.index.value]!) }}
  </p>
  <ul
    class="flex flex-wrap gap-x-4 gap-y-1 text-sm"
    :data-testid="`${name}-legend`"
    :aria-live="focused ? 'polite' : 'off'"
  >
    <li v-for="s in series" :key="s.key" class="flex min-w-0 items-center gap-2">
      <span
        class="inline-block size-3 shrink-0 rounded-sm"
        :style="{ backgroundColor: s.color }"
        aria-hidden="true"
      />
      <span class="min-w-0 tabular-nums wrap-anywhere">{{ legendText(s) }}</span>
    </li>
  </ul>
  <div class="sr-only">
    <table>
      <caption>
        {{
          caption
        }}
      </caption>
      <thead>
        <tr>
          <th scope="col">{{ t('usage.column.time') }}</th>
          <th v-for="s in series" :key="s.key" scope="col">{{ s.label }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="at in grid.centers" :key="at">
          <th scope="row">{{ timeLabel(at) }}</th>
          <td v-for="s in series" :key="s.key">{{ shown(s.spans, at) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
