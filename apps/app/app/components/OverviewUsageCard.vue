<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One account: its tokens over the range as a small line, its limits, its sign-in on each runner, its budget
// and a pause.
const props = defineProps<{
  card: ProviderCard
  bucketSeconds: number
  range: OverviewRange
  compact: boolean
}>()

const { t, locale } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

const badgeKey: Record<SignInBadge, string> = {
  signedIn: 'runner.signIn.signedIn',
  signedInKey: 'runner.signIn.signedInKey',
  signedOut: 'runner.signIn.signedOut',
  unknown: 'runner.signIn.unknown',
  checking: 'runner.signIn.badgeChecking',
}

const wide = computed(() => props.range === '1h' || props.range === '24h')
function tickX(at: number): string {
  return new Intl.DateTimeFormat(
    locale.value,
    wide.value ? { timeStyle: 'short' } : { dateStyle: 'short' },
  ).format(new Date(at))
}
const chartLabel = computed(() =>
  t('overview.usage.chartLabel', {
    name: accountTitle(props.card, t),
    latest: format.number(props.card.points.at(-1)?.y ?? 0),
  }),
)
</script>

<template>
  <UiCard class="min-w-0" data-testid="overview-usage-card">
    <UiCardHeader>
      <h3 class="leading-none font-semibold wrap-anywhere">{{ accountTitle(card, t) }}</h3>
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
      <template v-if="card.details">
        <div v-if="card.details.limits.length" class="flex flex-col gap-2" data-testid="overview-limits">
          <ProviderLimitBar
            v-for="limit in card.details.limits"
            :key="limit.window"
            :limit="limit"
            :provider="card.details.provider"
            :reserve="card.details.reserve_percent"
          />
        </div>
        <p v-else class="text-sm text-muted-foreground">
          {{ t('providers.limit.unavailable.not_reported') }}
        </p>
        <p v-if="card.details.runners.length === 0" class="text-sm text-muted-foreground">
          {{ t('overview.usage.noRunner') }}
        </p>
        <ul v-else class="flex flex-col gap-1" :aria-label="t('runner.signIn.list')">
          <li
            v-for="item in card.details.runners"
            :key="item.runner_id"
            class="flex min-w-0 flex-wrap items-center gap-2 text-sm"
          >
            <span class="min-w-0 wrap-anywhere">{{ item.runner_name }}</span>
            <UiBadge :variant="signInVariant(signInBadge(item.sign_in))">{{
              t(badgeKey[signInBadge(item.sign_in)])
            }}</UiBadge>
          </li>
        </ul>
      </template>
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
