<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The tokens of one provider over the range as a small line, with the budget and the pause under it.
const props = defineProps<{
  card: ProviderCard
  bucketSeconds: number
  range: OverviewRange
  compact: boolean
}>()

const { t, locale } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

const wide = computed(() => props.range === '1h' || props.range === '24h')
function tickX(at: number): string {
  return new Intl.DateTimeFormat(
    locale.value,
    wide.value ? { timeStyle: 'short' } : { dateStyle: 'short' },
  ).format(new Date(at))
}
const chartLabel = computed(() =>
  t('overview.usage.chartLabel', {
    name: props.card.label,
    latest: format.number(props.card.points.at(-1)?.y ?? 0),
  }),
)
</script>

<template>
  <UiCard data-testid="overview-usage-card">
    <UiCardHeader>
      <h3 class="leading-none font-semibold break-words">{{ card.label }}</h3>
      <UiCardDescription class="tabular-nums">
        {{ t('overview.stats.tokens', { tokens: format.number(card.tokenTotal) }) }}
      </UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-2">
      <div
        v-if="!compact && card.points.length > 0"
        role="img"
        :aria-label="chartLabel"
        data-testid="overview-usage-chart"
      >
        <RunnerMetricsChart
          :points="card.points"
          :top="null"
          :bucket-seconds="bucketSeconds"
          color="var(--chart-2)"
          :y-label="(value) => format.number(Math.round(value))"
          :x-label="tickX"
        />
      </div>
      <p v-else-if="card.points.length === 0" class="text-sm text-muted-foreground">
        {{ t('overview.usage.noPoints') }}
      </p>
      <p v-if="card.budgetToday !== null" class="text-sm text-muted-foreground tabular-nums">
        {{ t('overview.stats.budgetToday', { percent: format.percent(card.budgetToday) }) }}
      </p>
      <p v-if="card.budgetMonth !== null" class="text-sm text-muted-foreground tabular-nums">
        {{ t('overview.stats.budgetMonth', { percent: format.percent(card.budgetMonth) }) }}
      </p>
      <p v-if="card.pausedUntil" class="text-sm font-medium text-destructive">
        {{ t('overview.stats.paused', { time: format.dateTime(card.pausedUntil) }) }}
      </p>
      <NuxtLink :to="localePath('/usage')" class="w-fit text-sm underline underline-offset-4">
        {{ t('overview.usage.show') }}
      </NuxtLink>
    </UiCardContent>
  </UiCard>
</template>
