<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const localePath = useLocalePath()
useHead({ title: () => t('overview.title') })

// The view lives in the URL: the range, the compact mode and the selected task.
const rangeParam = useQueryParam('range')
const compactParam = useQueryParam('compact')
const { task, proposal, selected, selectNext } = useInboxSelection()

const range = computed<OverviewRange>({
  get: () => (isOverviewRange(rangeParam.value) ? rangeParam.value : defaultOverviewRange),
  set: (value) => {
    rangeParam.value = value === defaultOverviewRange ? null : value
  },
})
const rangeValue = computed({
  get: () => range.value as string,
  set: (value: string) => {
    if (isOverviewRange(value)) range.value = value
  },
})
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
const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => (now.value = Date.now()), 60_000)
})
onBeforeUnmount(() => clearInterval(timer))
const window = computed(() => seriesWindow(range.value, now.value))

const inbox = useInboxQuery()
const inboxDone = useInboxDoneQuery()
const scheduler = useSchedulerQuery()
const budgets = useBudgetsQuery()
const series = useUsageSeriesQuery(() => ({ ...window.value, group: 'account' }))
const accounts = useProviderAccountsQuery()
const runners = useRunnerListQuery()
const sessions = useSessionListQuery({ running: true })

// The overview still shows what is done and not seen yet: the status line no longer does.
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
  <SplitView :detail="selected !== null">
    <div class="flex flex-col gap-8">
      <header class="flex flex-wrap items-end justify-between gap-4">
        <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('overview.title') }}</h1>
        <div class="flex flex-wrap items-end gap-4">
          <FilterSelect v-model="rangeValue" :label="t('overview.rangeLabel')" :options="rangeOptions" />
          <div class="flex items-center gap-2 pb-2">
            <UiSwitch :id="compactId" v-model="compact" />
            <UiLabel :for="compactId" :title="t('overview.compactHint')">{{ t('overview.compact') }}</UiLabel>
          </div>
        </div>
      </header>

      <OverviewBlockers />

      <section class="flex flex-col gap-3">
        <ChatField link />
      </section>

      <TasksToday />

      <div class="grid items-start gap-8 md:grid-cols-2">
        <div class="flex min-w-0 flex-col gap-4">
          <OverviewNeedsYou :selected="selected" />
          <InboxOrchestrator :selected="selected" />
        </div>
        <OverviewSection
          :title="t('overview.stats.title')"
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
      </div>

      <OverviewSection
        :title="t('overview.hosts.title')"
        :status="hostStatus"
        :error="runners.query.error.value"
        :empty-title="t('overview.hosts.empty.title')"
        :empty-text="t('overview.hosts.empty.text')"
        @retry="runners.query.refetch()"
      >
        <template #empty-action>
          <UiButton as-child variant="outline">
            <NuxtLink :to="localePath('/runners')">{{ t('overview.hosts.empty.action') }}</NuxtLink>
          </UiButton>
        </template>
        <UiAlert v-if="runsFailed" variant="destructive" role="alert">
          <UiAlertDescription>
            <p>{{ t('overview.section.failed') }}</p>
            <UiButton variant="outline" size="sm" class="mt-3" @click="sessions.query.refetch()">
              {{ t('states.error.retry') }}
            </UiButton>
          </UiAlertDescription>
        </UiAlert>
        <div class="grid gap-4 lg:grid-cols-2">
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

      <OverviewSection
        :title="t('overview.usage.title')"
        :status="usageStatus"
        :error="series.error.value"
        :empty-title="t('overview.usage.empty.title')"
        :empty-text="t('overview.usage.empty.text')"
        @retry="series.refetch()"
      >
        <template #empty-action>
          <UiButton as-child variant="outline">
            <NuxtLink :to="localePath('/providers')">{{ t('overview.usage.empty.action') }}</NuxtLink>
          </UiButton>
        </template>
        <UiAlert v-if="accountsFailed" variant="destructive" role="alert">
          <UiAlertDescription>
            <p>{{ t('overview.usage.failed') }}</p>
            <UiButton variant="outline" size="sm" class="mt-3" @click="accounts.refetch()">
              {{ t('states.error.retry') }}
            </UiButton>
          </UiAlertDescription>
        </UiAlert>
        <div class="grid gap-4 lg:grid-cols-2">
          <OverviewUsageCard
            v-for="card in cards"
            :key="card.account"
            :card="card"
            :bucket-seconds="window.bucketSeconds"
            :range="range"
            :compact="compact"
          />
        </div>
        <p class="max-w-3xl text-sm text-muted-foreground">{{ t('overview.usage.hint') }}</p>
      </OverviewSection>

      <OverviewUsageReview />
    </div>
    <template #detail>
      <ProposalDetail
        v-if="proposal"
        :id="proposal"
        :key="proposal"
        @decided="selectNext(inbox.items.value)"
      />
      <TaskDetail
        v-else-if="task"
        :task-id="task"
        variant="panel"
        @responded="(audience) => selectNext(inbox.items.value, audience)"
      />
    </template>
  </SplitView>
</template>
