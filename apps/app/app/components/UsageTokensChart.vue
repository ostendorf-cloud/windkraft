<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The tokens over time as stacked bars of input, output, cache read and cache write, drawn as plain SVG
// (the policy of the app forbids a chart library, see RunnerMetricsChart). The legend names the colors and a
// table for screen readers has the same numbers.
const props = defineProps<{
  range: UsageRange
  entries: UsageEntry[]
}>()

const { t, locale } = useI18n()
const format = useFormat()
const box = chartBox

const names = computed(() => Object.fromEntries(tokenSeries.map((s) => [s.key, t(`usage.tokens.${s.key}`)])))
const buckets = computed(() => tokenBuckets(props.range, props.entries))
const bars = computed(() =>
  stackedBars(
    buckets.value,
    tokenSeries.map((s) => s.key),
    null,
  ),
)
const colors = Object.fromEntries(tokenSeries.map((s) => [s.key, s.color]))
const withTime = computed(() => bucketSizeMs(props.range) < 24 * 60 * 60 * 1000)

function timeLabel(at: number): string {
  return new Intl.DateTimeFormat(
    locale.value,
    withTime.value
      ? { dateStyle: 'short', timeStyle: 'short', timeZone: 'UTC' }
      : { dateStyle: 'short', timeZone: 'UTC' },
  ).format(new Date(at))
}
const total = computed(() =>
  buckets.value.reduce((sum, b) => sum + Object.values(b.values).reduce((a, v) => a + v, 0), 0),
)
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-tokens">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.tokens.title') }}</h2>
      <UiCardDescription>{{ t('usage.tokens.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-3">
      <p v-if="total === 0" class="text-sm text-muted-foreground" role="status">
        {{ t('usage.empty.range') }}
      </p>
      <template v-else>
        <svg
          :viewBox="`0 0 ${box.width} ${box.height}`"
          class="h-48 w-full"
          role="img"
          :aria-label="t('usage.tokens.chartLabel', { tokens: format.number(total) })"
          focusable="false"
          data-testid="usage-tokens-chart"
        >
          <g class="text-xs">
            <template v-for="tick in bars.yTicks" :key="`y${tick.y}`">
              <line
                :x1="box.left"
                :x2="box.width - box.right"
                :y1="tick.y"
                :y2="tick.y"
                class="stroke-border"
                stroke-width="1"
              />
              <text :x="box.left - 6" :y="tick.y + 4" text-anchor="end" class="fill-muted-foreground">
                {{ format.compact(tick.value) }}
              </text>
            </template>
            <text
              v-for="(tick, i) in bars.xTicks"
              :key="`x${tick.x}`"
              :x="tick.x"
              :y="box.height - 6"
              :text-anchor="
                i === 0 && bars.xTicks.length > 1
                  ? 'start'
                  : i === bars.xTicks.length - 1 && i > 0
                    ? 'end'
                    : 'middle'
              "
              class="fill-muted-foreground"
            >
              {{ timeLabel(tick.at) }}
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
          />
        </svg>
        <ul class="flex flex-wrap gap-x-4 gap-y-1 text-sm" data-testid="usage-tokens-legend">
          <li v-for="s in tokenSeries" :key="s.key" class="flex items-center gap-2">
            <span
              class="inline-block size-3 rounded-sm"
              :style="{ backgroundColor: s.color }"
              aria-hidden="true"
            />
            {{ names[s.key] }}
          </li>
        </ul>
        <!-- The table sits in a box that clips it, so its wide content adds nothing to the width of the page. -->
        <div class="sr-only">
          <table>
            <caption>
              {{
                t('usage.tokens.caption')
              }}
            </caption>
            <thead>
              <tr>
                <th scope="col">{{ t('usage.column.time') }}</th>
                <th v-for="s in tokenSeries" :key="s.key" scope="col">{{ names[s.key] }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="bucket in buckets" :key="bucket.at">
                <th scope="row">{{ timeLabel(bucket.at) }}</th>
                <td v-for="s in tokenSeries" :key="s.key">{{ format.number(bucket.values[s.key] ?? 0) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </UiCardContent>
  </UiCard>
</template>
