<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The details behind the numbers of the overview, in the panel at the side: the tasks of today with the
// agents, the usage and the limits of each account, and each runner with its history and its live runs. The
// range and the compact mode live in the URL.
const props = defineProps<{ part: OverviewDetailsPart }>()

const { t } = useI18n()
const localePath = useLocalePath()
const details = useOverviewDetails()

const tab = computed({
  get: () => props.part,
  set: (value: OverviewDetailsPart) => {
    details.param.value = value
  },
})
const tabs = computed(() => [
  { value: 'totals' as const, label: t('overview.details.totals') },
  { value: 'accounts' as const, label: t('overview.usage.title') },
  { value: 'runners' as const, label: t('overview.hosts.title') },
])

const compactParam = useQueryParam('compact')
const { preset: range, presetValue: rangeValue } = useTimeRange(isOverviewRange, defaultOverviewRange)
const rangeOptions = computed(() =>
  overviewRanges.map((value) => ({ value, label: t(`overview.range.${value}`) })),
)
const compact = computed({
  get: () => compactParam.value === '1',
  set: (value: boolean) => {
    compactParam.value = value ? '1' : null
  },
})
const compactId = useId()

// The window of the usage moves with the clock, once a minute.
const now = useNow()
const window = computed(() => seriesWindow(range.value, now.value))

const inbox = useInboxQuery()
const inboxDone = useInboxDoneQuery()
const scheduler = useSchedulerQuery()
const budgets = useBudgetsQuery()
const series = useUsageSeriesQuery(() => ({ ...window.value, group: 'account' }))
const accounts = useProviderAccountsQuery()
const runners = useRunnerListQuery()
const sessions = useSessionListQuery({ running: true }, { all: true })

const counts = computed(() => ({
  ...agentCounts(inbox.total.value, scheduler.data.value),
  done: inboxDone.total.value ?? 0,
}))
const cards = computed(() => providerCards(series.data.value, accounts.data.value?.items, budgets.data.value))
const accountsFailed = computed(() => accounts.status.value === 'error' && !accounts.data.value)
const runs = computed(() => runsByRunner(sessions.items.value))

const usageStatus = computed<ViewStatus>(() => {
  if (series.status.value === 'pending' || accounts.status.value === 'pending') return 'loading'
  if (series.status.value === 'error' && !series.data.value) return 'error'
  return cards.value.length > 0 || accountsFailed.value ? 'content' : 'empty'
})
// The counts show without usage, so the numbers section is never empty.
const statsStatus = computed<ViewStatus>(() =>
  usageStatus.value === 'empty' ? 'content' : usageStatus.value,
)
const hostStatus = useViewState(runners.query, () => runners.items.value.length)
const runsFailed = computed(() => sessions.query.error.value)
</script>

<template>
  <section class="flex min-w-0 flex-col gap-6" data-testid="overview-details">
    <header class="flex flex-col gap-4 pr-10">
      <UiSheetTitle class="text-lg font-semibold">{{ t('overview.details.title') }}</UiSheetTitle>
      <div class="flex flex-wrap items-end gap-3">
        <FilterSelect v-model="rangeValue" :label="t('overview.rangeLabel')" :options="rangeOptions" />
        <div class="flex items-center gap-2 pb-2">
          <UiSwitch :id="compactId" v-model="compact" />
          <UiLabel :for="compactId" :title="t('overview.compactHint')">{{ t('overview.compact') }}</UiLabel>
        </div>
      </div>
    </header>
    <UiTabs v-model="tab" class="gap-6">
      <UiTabsList class="w-full">
        <UiTabsTrigger v-for="item in tabs" :key="item.value" :value="item.value">{{
          item.label
        }}</UiTabsTrigger>
      </UiTabsList>

      <UiTabsContent value="totals" class="flex min-w-0 flex-col gap-6">
        <TasksToday />
        <OverviewSection
          :title="t('overview.stats.title')"
          shape="cards"
          :count="2"
          :status="statsStatus"
          :error="series.error.value"
          :empty-title="t('overview.stats.empty.title')"
          :empty-text="t('overview.stats.empty.text')"
          @retry="series.refetch()"
        >
          <OverviewStats :cards="cards" :counts="counts" :runs="series.data.value?.totals.runs ?? null" />
          <p v-if="cards.length === 0" class="text-sm text-muted-foreground">
            {{ t('overview.stats.noUsage') }}
          </p>
        </OverviewSection>
      </UiTabsContent>

      <UiTabsContent value="accounts" class="flex min-w-0 flex-col gap-6">
        <OverviewSection
          :title="t('overview.usage.title')"
          shape="cards"
          :count="2"
          :status="usageStatus"
          :error="series.error.value"
          :empty-title="t('overview.usage.empty.title')"
          :empty-text="t('overview.usage.empty.text')"
          @retry="series.refetch()"
        >
          <template #actions>
            <NuxtLink :to="localePath('/providers')" class="text-sm underline underline-offset-4">{{
              t('overview.usage.empty.action')
            }}</NuxtLink>
          </template>
          <LoadError
            v-if="accountsFailed"
            :error="accounts.error.value"
            :title="t('overview.usage.failed')"
            @retry="accounts.refetch()"
          />
          <div class="grid gap-4">
            <OverviewUsageCard
              v-for="card in cards"
              :key="card.account"
              :card="card"
              :bucket-seconds="window.bucketSeconds"
              :range="range"
              :compact="compact"
            />
          </div>
          <p class="text-sm text-muted-foreground">{{ t('overview.usage.hint') }}</p>
        </OverviewSection>
        <OverviewUsageReview />
      </UiTabsContent>

      <UiTabsContent value="runners" class="min-w-0">
        <OverviewSection
          :title="t('overview.hosts.title')"
          shape="cards"
          :count="2"
          :status="hostStatus"
          :error="runners.query.error.value"
          :empty-title="t('overview.hosts.empty.title')"
          :empty-text="t('overview.hosts.empty.text')"
          @retry="runners.query.refetch()"
        >
          <template #actions>
            <NuxtLink :to="localePath('/runners')" class="text-sm underline underline-offset-4">{{
              t('overview.hosts.empty.action')
            }}</NuxtLink>
          </template>
          <LoadError
            v-if="runsFailed"
            :error="runsFailed"
            :title="t('overview.hosts.runsFailed')"
            @retry="sessions.query.refetch()"
          />
          <div class="grid gap-4">
            <OverviewHostCard
              v-for="runner in runners.items.value"
              :key="runner.id"
              :runner="runner"
              :runs="runs.get(runner.id) ?? []"
              :range="range"
              :compact="compact"
            />
          </div>
        </OverviewSection>
      </UiTabsContent>
    </UiTabs>
  </section>
</template>
