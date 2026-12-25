<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Values over time as stacked bars, drawn as plain SVG (the policy of the app forbids a chart library,
// see RunnerMetricsChart). The legend names the colors and a table for screen readers has the same
// numbers. An optional dashed line with a label steps over the bars. With `marked` the graph takes part in
// the shared marker of its page.
const props = defineProps<{
  buckets: StackBucket[]
  /** The series from the bottom of the stack. `legend` is the text of the legend when it says more than the name. */
  series: readonly { key: string; label: string; color: string; legend?: string }[]
  /** Names the test ids: `<name>-chart` and `<name>-legend`. */
  name: string
  chartLabel: string
  caption: string
  /** The time of a bucket, for the table. */
  timeLabel: (at: number) => string
  /** The time of a bucket at the axis, one entry per line. */
  tickLabel: (at: number) => readonly string[]
  /** A value in the table. */
  format: (value: number) => string
  /** A value at the y axis. */
  formatTick: (value: number) => string
  top?: number | null
  /** One value per bucket, `null` where none is known. */
  line?: { values: readonly (number | null)[]; label: string } | null
  /** The marked time, `null` for none. Left out, the graph has no marker. */
  marked?: number | null
  /** The text a pointer shows on one part of a bar. */
  tip?: (bucket: number, series: string) => string
  /** More columns of the table, after the series. */
  columns?: readonly { label: string; value: (bucket: number) => string }[]
  /** Whether anything is known about a bucket. The table names an unknown one, and its value is not 0. */
  known?: (bucket: number) => boolean
  /** Makes the legend entries buttons that switch a series off and on. The last shown one stays. */
  switchable?: boolean
}>()

const emit = defineEmits<{ mark: [at: number | null] }>()
const { t } = useI18n()
const box = chartBox
const width = useElementWidth(useTemplateRef<SVGSVGElement>('drawing'))

const interactive = computed(() => props.marked !== undefined)
const marker = useChartMarker(
  () => props.buckets.map((b) => b.at),
  () => props.marked ?? null,
  (at) => emit('mark', at),
  width,
)

// The series that are switched off. The table for screen readers keeps them.
const off = ref(new Set<string>())
const shown = computed(() => props.series.filter((s) => !off.value.has(s.key)).map((s) => s.key))
function toggle(key: string) {
  const next = new Set(off.value)
  if (!next.delete(key) && shown.value.length > 1) next.add(key)
  off.value = next
}

const bars = computed(() =>
  stackedBars(props.buckets, shown.value, props.top ?? null, width.value, props.line?.values ?? []),
)
const cell = (bucket: number, value: number | undefined) =>
  props.known && !props.known(bucket) ? t('activity.unknown') : props.format(value ?? 0)
const colors = computed(() => Object.fromEntries(props.series.map((s) => [s.key, s.color])))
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
  >
    <g class="text-xs">
      <template v-for="tick in bars.yTicks" :key="`y${tick.y}`">
        <line
          :x1="box.left"
          :x2="width - box.right"
          :y1="tick.y"
          :y2="tick.y"
          class="stroke-border"
          stroke-width="1"
        />
        <text :x="box.left - 6" :y="tick.y + 4" text-anchor="end" class="fill-muted-foreground">
          {{ formatTick(tick.value) }}
        </text>
      </template>
      <text
        v-for="tick in bars.xTicks"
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
    <rect
      v-for="rect in bars.rects"
      :key="`${rect.bucket}${rect.series}`"
      :x="rect.x"
      :y="rect.y"
      :width="rect.width"
      :height="rect.height"
      :fill="colors[rect.series]"
    >
      <title v-if="tip">{{ tip(rect.bucket, rect.series) }}</title>
    </rect>
    <g v-if="line" class="text-xs" :data-testid="`${name}-line`">
      <path
        v-if="bars.linePath"
        :d="bars.linePath"
        fill="none"
        class="stroke-foreground"
        stroke-width="1.5"
        stroke-dasharray="6 4"
      />
      <text
        :x="width - box.right"
        :y="Math.max((bars.lineY ?? box.top + 14) - 4, 10)"
        text-anchor="end"
        class="fill-foreground stroke-card"
        paint-order="stroke"
        stroke-width="3"
      >
        {{ line.label }}
      </text>
    </g>
    <line
      v-if="interactive && marker.index.value !== null"
      :x1="bucketCenter(marker.index.value, buckets.length, width)"
      :x2="bucketCenter(marker.index.value, buckets.length, width)"
      :y1="box.top"
      :y2="box.height - box.bottom"
      class="pointer-events-none stroke-foreground"
      stroke-width="1"
      :data-testid="`${name}-marker`"
    />
  </svg>
  <ul class="flex flex-wrap gap-x-4 gap-y-1 text-sm" :data-testid="`${name}-legend`">
    <li v-for="s in series" :key="s.key" class="flex min-w-0 items-center">
      <component
        :is="switchable ? 'button' : 'span'"
        :type="switchable ? 'button' : undefined"
        :aria-pressed="switchable ? !off.has(s.key) : undefined"
        :aria-disabled="switchable && shown.length === 1 && !off.has(s.key) ? true : undefined"
        class="flex min-w-0 items-center gap-2 rounded-sm text-left"
        :class="switchable && 'min-h-6 cursor-pointer focus-visible:outline-2 focus-visible:outline-ring'"
        @click="switchable && toggle(s.key)"
      >
        <span
          class="inline-block size-3 shrink-0 rounded-sm border-2"
          :style="{ borderColor: s.color, backgroundColor: off.has(s.key) ? 'transparent' : s.color }"
          aria-hidden="true"
        />
        <span
          class="min-w-0 [overflow-wrap:anywhere]"
          :class="off.has(s.key) && 'text-muted-foreground line-through'"
          >{{ s.legend ?? s.label }}</span
        >
      </component>
    </li>
  </ul>
  <!-- The table sits in a box that clips it, so its wide content adds nothing to the width of the page. -->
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
          <th v-for="c in columns ?? []" :key="c.label" scope="col">{{ c.label }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="(bucket, i) in buckets" :key="bucket.at">
          <th scope="row">{{ timeLabel(bucket.at) }}</th>
          <td v-for="s in series" :key="s.key">{{ cell(i, bucket.values[s.key]) }}</td>
          <td v-for="c in columns ?? []" :key="c.label">{{ c.value(i) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
