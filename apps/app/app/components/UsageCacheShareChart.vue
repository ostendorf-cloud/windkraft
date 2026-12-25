<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The cache share of each bucket as one line from 0 to 100 percent. A bucket without input is a gap.
const props = defineProps<{
  range: UsageRange
  entries: UsageEntry[]
}>()

const { t, locale } = useI18n()
const format = useFormat()

const buckets = computed(() => bucketStarts(props.range))
const values = computed(() => cacheShareBuckets(props.range, props.entries))
const series = computed(() => [
  {
    key: 'cacheShare',
    label: t('usage.cacheShare.series'),
    color: 'var(--usage-cache-read)',
    values: values.value,
  },
])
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
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-share">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.cacheShare.title') }}</h2>
      <UiCardDescription>{{ t('usage.cacheShare.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-3">
      <p v-if="values.every((v) => v === null)" class="text-sm text-muted-foreground" role="status">
        {{ t('usage.empty.range') }}
      </p>
      <LinesChart
        v-else
        name="usage-share"
        :buckets="buckets"
        :series="series"
        :chart-label="t('usage.cacheShare.chartLabel')"
        :caption="t('usage.cacheShare.caption')"
        :time-label="timeLabel"
        :tick-label="tickLabel"
        :format="format.share"
        :top="100"
      />
    </UiCardContent>
  </UiCard>
</template>
