<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The weekly and the five hour limit of each account over time, with the resets and, for the week, the
// forecast. A limit belongs to an account: the account filter applies here, the project filter does not.
const props = defineProps<{
  range: UsageRange
  /** The range is one of the fixed ones, not two dates. */
  preset: boolean
  /** The time of the page, the one its ranges count back from. */
  now: number
  /** The accounts of the server, or `null` while they are not there. */
  accounts: Schemas['ProviderAccount'][] | null
  /** Why the accounts could not be loaded. */
  accountsError?: unknown
  /** The history of each window, `null` while it is not there. */
  week: Schemas['LimitActivity'] | null
  fiveHour: Schemas['LimitActivity'] | null
  weekStatus: ViewStatus
  fiveHourStatus: ViewStatus
  weekError?: unknown
  fiveHourError?: unknown
  /** The account of the filter: only this one shows. Empty shows all. */
  only?: string | null
}>()
const emit = defineEmits<{ retry: [window: LimitWindowName]; retryAccounts: [] }>()

const { t } = useI18n()
const format = useFormat()

const view = computed(() => {
  const now = props.now
  const histories = {
    week: historyOf(props.week, 'week', props.only),
    five_hour: historyOf(props.fiveHour, 'five_hour', props.only),
  }
  const { shown, hidden } = chosenAccounts([histories.week, histories.five_hour])
  const accounts = (props.accounts ?? []).filter((a) => !props.only || a.name === props.only)
  const limitOf = (account: string, window: LimitWindowName) =>
    accounts.find((a) => a.name === account)?.limits.find((l) => l.window === window)

  const card = (window: LimitWindowName) => {
    const history = histories[window]
    const drawn = shown.filter((name) => history.has(name))
    const week = window === 'week'
    const asked = week ? weekRange(props.range, props.preset) : fiveHourRange(props.range)
    const answer = week ? props.week : props.fiveHour
    const range = chartAxis(
      asked,
      answer ? { from: Date.parse(answer.from), to: Date.parse(answer.to) } : null,
      week ? drawn.map((name) => limitOf(name, window)) : [],
      now,
    )
    return {
      window,
      key: week ? 'week' : 'fiveHour',
      name: week ? 'usage-week' : 'usage-five-hour',
      status: week ? props.weekStatus : props.fiveHourStatus,
      error: week ? props.weekError : props.fiveHourError,
      cut: !week && fiveHourRange(props.range).cut,
      range,
      series: drawn.map((name) => ({
        key: name,
        label: name,
        color: `var(--series-${shown.indexOf(name) + 1})`,
        spans: history.get(name)!,
        resets: resetMarks(history.get(name)!, now),
        even: week ? evenUse(limitOf(name, window), asked, now) : null,
      })),
      missing: accounts
        .filter((a) => !history.has(a.name))
        .map((a) => ({ account: a.name, reason: missingReason(limitOf(a.name, window)) })),
      // Without the accounts there is no reading to judge by.
      forecasts:
        week && props.accounts
          ? drawn.map((name) => {
              const provider = accounts.find((a) => a.name === name)?.provider
              const outlook = provider ? limitOutlook(limitOf(name, window), provider, now) : null
              return {
                account: name,
                color: outlook?.pace ? paceClasses[outlook.pace].text : '',
                ...(outlook?.forecast ?? { kind: 'none' as const }),
              }
            })
          : [],
    }
  }
  return { cards: [card('week'), card('five_hour')], hidden }
})

const time = (at: number) => format.dateTime(new Date(at).toISOString())

function forecastText(item: Forecast & { account: string }): string {
  const values = {
    account: item.account,
    time: item.kind === 'runsOut' ? time(item.at) : '',
    reset: 'resetsAt' in item ? time(item.resetsAt) : '',
  }
  return t(`usage.limits.forecast.${item.kind}`, values)
}

function missingText(item: { account: string; reason: MissingReason }): string {
  if (item.reason === 'notListed' || item.reason === 'noneInRange')
    return t(`usage.limits.${item.reason}`, { account: item.account })
  return t('usage.limits.unavailable', {
    account: item.account,
    reason: t(`providers.limit.unavailable.${item.reason}`),
  })
}
</script>

<template>
  <UiCard v-for="card in view.cards" :key="card.window" class="min-w-0" :data-testid="card.name">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t(`usage.limits.${card.key}.title`) }}</h2>
      <UiCardDescription>{{ t(`usage.limits.${card.key}.text`) }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-3">
      <ViewState
        :status="card.status"
        :error="card.error"
        :error-title="t('usage.limits.failed')"
        shape="chart"
        @retry="emit('retry', card.window)"
      >
        <p v-if="card.cut" class="text-sm text-muted-foreground">{{ t('usage.limits.fiveHour.cut') }}</p>
        <LimitChart
          v-if="card.series.length > 0"
          :name="card.name"
          :range="card.range"
          :series="card.series"
          :chart-label="t(`usage.limits.${card.key}.chartLabel`)"
          :caption="t(`usage.limits.${card.key}.caption`)"
        />
        <p v-if="view.hidden > 0" class="text-sm text-muted-foreground">
          {{ t('usage.limits.hidden', { count: view.hidden }, view.hidden) }}
        </p>
        <ul
          v-if="card.forecasts.length > 0"
          class="flex flex-col gap-1 text-sm"
          :data-testid="`${card.name}-forecasts`"
        >
          <li v-for="item in card.forecasts" :key="item.account" class="wrap-anywhere" :class="item.color">
            {{ forecastText(item) }}
          </li>
        </ul>
        <ul
          v-if="card.missing.length > 0"
          class="flex flex-col gap-1 text-sm text-muted-foreground"
          :data-testid="`${card.name}-missing`"
        >
          <li v-for="item in card.missing" :key="item.account" class="wrap-anywhere">
            {{ missingText(item) }}
          </li>
        </ul>
        <LoadError
          v-if="!accounts && accountsError"
          :error="accountsError"
          :title="t('usage.limits.accountsFailed')"
          @retry="emit('retryAccounts')"
        />
        <p
          v-if="accounts && card.series.length === 0 && card.missing.length === 0"
          class="text-sm text-muted-foreground"
          role="status"
        >
          {{ t('usage.limits.none') }}
        </p>
        <p v-if="card.window === 'week'" class="text-sm text-muted-foreground">
          {{ t('usage.limits.week.explain') }}
        </p>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
