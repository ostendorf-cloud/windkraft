<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One line per series over the buckets of the page, drawn as plain SVG like the other charts. An unknown
// value is a gap. The legend shows the values at the marked time, and a table for screen readers has them
// all.
const props = defineProps<{
  buckets: readonly number[]
  series: readonly { key: string; label: string; color: string; values: readonly (number | null)[] }[]
  name: string
  chartLabel: string
  caption: string
  timeLabel: (at: number) => string
  /** The time of a bucket at the axis, one entry per line. */
  tickLabel: (at: number) => readonly string[]
  format: (value: number) => string
  /** The top of the y axis, which starts at 0. */
  top: number
  marked?: number | null
  /** The graph takes part in the shared marker of its page. */
  interactive?: boolean
}>()

const emit = defineEmits<{ mark: [at: number | null] }>()
const { t } = useI18n()
const box = chartBox
const width = useElementWidth(useTemplateRef<SVGSVGElement>('drawing'))

const marker = useChartMarker(
  () => props.buckets,
  () => (props.interactive ? (props.marked ?? null) : null),
  (at) => emit('mark', at),
  width,
)
const focused = ref(false)

// A value between two gaps has no line to stand on, so it is drawn as a dot.
const lines = computed(() =>
  props.series.map((s) => ({
    ...s,
    path: bucketLine(s.values, props.top, width.value),
    dots: s.values.flatMap((v, i) =>
      v === null || (s.values[i - 1] ?? null) !== null || (s.values[i + 1] ?? null) !== null
        ? []
        : [
            {
              x: bucketCenter(i, s.values.length, width.value),
              y: box.height - box.bottom - (v / props.top) * (box.height - box.top - box.bottom),
            },
          ],
    ),
  })),
)
const yTicks = computed(() =>
  [0, 0.5, 1].map((f) => ({
    y: box.height - box.bottom - f * (box.height - box.top - box.bottom),
    value: props.top * f,
  })),
)
const xTicks = computed(() => {
  const count = props.buckets.length
  if (count === 0) return []
  const picks = [...new Set([0, Math.floor((count - 1) / 2), count - 1])]
  return placeTicks(
    picks.map((i) => ({ x: bucketCenter(i, count, width.value), at: props.buckets[i]! })),
    width.value,
  )
})
const shown = (value: number | null | undefined) =>
  value === null || value === undefined ? t('activity.unknown') : props.format(value)
const legendText = (s: (typeof props.series)[number]) =>
  marker.index.value === null ? s.label : `${s.label}: ${shown(s.values[marker.index.value])}`
</script>

<template>
  <svg
    ref="drawing"
    :viewBox="`0 0 ${width} ${box.height}`"
    class="h-46 w-full"
    :class="interactive && 'touch-pan-y rounded-sm focus-visible:outline-2 focus-visible:outline-ring'"
    :role="interactive ? 'group' : 'img'"
    :aria-label="chartLabel"
    :tabindex="interactive ? 0 : undefined"
    :focusable="interactive ? 'true' : 'false'"
    :data-testid="`${name}-chart`"
    v-on="interactive ? { pointermove: marker.point, pointerdown: marker.point, keydown: marker.key } : {}"
    @focus="focused = true"
    @blur="focused = false"
  >
    <g class="text-xs">
      <template v-for="tick in yTicks" :key="tick.y">
        <line :x1="box.left" :x2="width - box.right" :y1="tick.y" :y2="tick.y" class="stroke-border" />
        <text :x="box.left - 6" :y="tick.y + 4" text-anchor="end" class="fill-muted-foreground">
          {{ format(tick.value) }}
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
        <tspan v-for="(part, n) in tickLabel(tick.at)" :key="n" :x="tick.x" :dy="n === 0 ? 0 : 14">
          {{ part }}
        </tspan>
      </text>
    </g>
    <g v-for="line in lines" :key="line.key">
      <path
        :d="line.path"
        fill="none"
        :stroke="line.color"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
      <circle v-for="dot in line.dots" :key="dot.x" :cx="dot.x" :cy="dot.y" r="3.5" :fill="line.color" />
    </g>
    <line
      v-if="marker.index.value !== null"
      :x1="bucketCenter(marker.index.value, buckets.length, width)"
      :x2="bucketCenter(marker.index.value, buckets.length, width)"
      :y1="box.top"
      :y2="box.height - box.bottom"
      class="pointer-events-none stroke-foreground"
      :data-testid="`${name}-marker`"
    />
  </svg>
  <p v-if="marker.index.value !== null" class="text-sm font-medium tabular-nums">
    {{ timeLabel(buckets[marker.index.value]!) }}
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
      <span class="min-w-0 tabular-nums [overflow-wrap:anywhere]">{{ legendText(s) }}</span>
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
        <tr v-for="(at, i) in buckets" :key="at">
          <th scope="row">{{ timeLabel(at) }}</th>
          <td v-for="s in series" :key="s.key">{{ shown(s.values[i]) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
