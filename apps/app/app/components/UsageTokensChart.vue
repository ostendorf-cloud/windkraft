<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The tokens over time as stacked bars of input, output, cache read and cache write.
const props = defineProps<{
  range: UsageRange
  entries: UsageEntry[]
}>()

const { t, locale } = useI18n()
const format = useFormat()

const series = computed(() =>
  tokenSeries.map((s) => ({ key: s.key, color: s.color, label: t(`usage.tokens.${s.key}`) })),
)
const buckets = computed(() => tokenBuckets(props.range, props.entries))
const withTime = computed(() => bucketSizeMs(props.range) < 24 * 60 * 60 * 1000)

function timeLabel(at: number): string {
  return new Intl.DateTimeFormat(
    locale.value,
    withTime.value
      ? { dateStyle: 'short', timeStyle: 'short', timeZone: 'UTC' }
      : { dateStyle: 'short', timeZone: 'UTC' },
  ).format(new Date(at))
}
const tickLabel = (at: number) => utcTickLines(locale.value, at, !withTime.value)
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
      <StackedBarsChart
        v-else
        name="usage-tokens"
        :buckets="buckets"
        :series="series"
        :chart-label="t('usage.tokens.chartLabel', { tokens: format.number(total) })"
        :caption="t('usage.tokens.caption')"
        :time-label="timeLabel"
        :tick-label="tickLabel"
        :format="format.number"
        :format-tick="format.compact"
        switchable
      />
    </UiCardContent>
  </UiCard>
</template>
