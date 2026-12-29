<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()
useHead({ title: () => t('nav.usage') })

// The range and the filters live in the URL, so that a reload and a shared link show the same page.
const now = ref(new Date())
const defaults = lastDays(now.value, 7)
const rangeParam = useQueryParam('range')
const fromParam = useQueryParam('from')
const toParam = useQueryParam('to')
const projectParam = useQueryParam('project')
const accountParam = useQueryParam('account')
const sessionsParam = useQueryParam('sessions')
const sessions = computed({
  get: () => (isUsageSessions(sessionsParam.value) ? sessionsParam.value : 'all') as string,
  set: (value: string) => (sessionsParam.value = isUsageSessions(value) && value !== 'all' ? value : null),
})

const preset = computed<UsagePreset>({
  get: () => (isUsagePreset(rangeParam.value) ? rangeParam.value : defaultUsagePreset),
  set: (value) => {
    now.value = new Date()
    rangeParam.value = value === defaultUsagePreset ? null : value
  },
})
const presetValue = computed({
  get: () => preset.value as string,
  set: (value: string) => {
    if (isUsagePreset(value)) preset.value = value
  },
})
const from = computed({
  get: () => fromParam.value ?? defaults.from,
  set: (value: string) => {
    fromParam.value = value === defaults.from ? null : value
  },
})
const to = computed({
  get: () => toParam.value ?? defaults.to,
  set: (value: string) => {
    toParam.value = value === defaults.to ? null : value
  },
})
const projectValue = computed({
  get: () => projectParam.value ?? '',
  set: (value: string) => (projectParam.value = value || null),
})
const accountValue = computed({
  get: () => accountParam.value ?? '',
  set: (value: string) => (accountParam.value = value || null),
})

const range = computed<UsageRange | null>(() =>
  preset.value === 'custom'
    ? rangeFor({ from: from.value, to: to.value }, now.value)
    : rangeFor({ preset: preset.value }, now.value),
)
const filters = computed<UsageFilters>(() => ({
  project: projectParam.value,
  account: accountParam.value,
  sessions: sessions.value === 'all' ? null : (sessions.value as UsageSessions),
}))

function summaryFilter(key: string) {
  const param = useQueryParam(key)
  return computed({
    get: () => param.value ?? '',
    set: (value: string) => {
      param.value = value || null
    },
  })
}
const step = summaryFilter('step')
const provider = summaryFilter('provider')
const workflow = summaryFilter('workflow')
const attribution = useAttributionQuery(() =>
  range.value && sessions.value !== 'external'
    ? {
        ...summaryWindow(range.value),
        project: projectParam.value || undefined,
        account: accountParam.value || undefined,
        step: step.value || undefined,
        provider: provider.value || undefined,
        workflow: workflow.value || undefined,
      }
    : null,
)

const total = useUsageSection(range, filters, '')
const models = useUsageSection(range, filters, 'model')
const agentTypes = useUsageSection(range, filters, 'agent_type')
const steps = useUsageSection(range, filters, 'step')
const projectsUsage = useUsageSection(range, filters, 'project')
const accountsUsage = useUsageSection(range, filters, 'account')
const tasksUsage = useUsageSection(range, filters, 'task')
const sections = [total, models, agentTypes, steps, projectsUsage, accountsUsage, tasksUsage]

// A range ends with the bucket that runs now, so the page moves on and reads the next one when it ends.
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => (now.value = new Date()), 60_000)
})
onUnmounted(() => clearInterval(timer))

// The history of the limits has ranges of its own: the week chart shows at least a week.
function limitQuery(window: LimitWindowName, rangeOf: (range: UsageRange) => TimeSpan) {
  return useLimitActivityQuery(
    () => {
      const span = range.value ? rangeOf(range.value) : null
      return {
        from: span ? new Date(span.from).toISOString() : '',
        to: span ? new Date(span.to).toISOString() : '',
        window,
        account: accountParam.value,
      }
    },
    () => range.value !== null,
  )
}
const weekLimits = limitQuery('week', (r) => weekRange(r, preset.value !== 'custom'))
const fiveHourLimits = limitQuery('five_hour', fiveHourRange)
const limits = [weekLimits, fiveHourLimits]

const projects = useProjectListQuery(false)
const accounts = useProviderAccountsQuery()

const presetOptions = computed(() =>
  usagePresets.map((value) => ({ value, label: t(`usage.range.${value}`) })),
)
const projectOptions = computed(() => [
  { value: '', label: t('usage.allProjects') },
  ...projects.items.value.map((p) => ({ value: p.id, label: p.name })),
])
const accountOptions = computed(() => [
  { value: '', label: t('usage.allAccounts') },
  ...(accounts.data.value?.items ?? []).map((a) => ({ value: a.name, label: a.name })),
])

const sessionOptions = computed(() =>
  usageSessions.map((value) => ({ value, label: t(`usage.sessions.${value}`) })),
)

const status = computed<ViewStatus>(() => {
  if (!range.value) return 'content'
  if (total.status.value === 'pending' && !total.hasData.value) return 'loading'
  if (total.status.value === 'error' && !total.hasData.value) return 'error'
  return 'content'
})
// Each card has the states of its own reads.
function sectionState(section: ReturnType<typeof useUsageSection>) {
  return pickViewStatus(section.status.value, section.hasData.value ? 1 : 0)
}
const attributionStatus = useViewState(attribution, () => (attribution.data.value ? 1 : 0))
const weekStatus = useViewState(weekLimits, () => (weekLimits.data.value ? 1 : 0))
const fiveHourStatus = useViewState(fiveHourLimits, () => (fiveHourLimits.data.value ? 1 : 0))
function retryLimit(window: LimitWindowName) {
  void (window === 'week' ? weekLimits : fiveHourLimits).refetch()
}
const mainError = computed(() => total.error.value)

const linesOfSection = (section: ReturnType<typeof useUsageSection>) =>
  computed(() => linesOf(section.groups.value, section.totals.value?.sums ?? null))
const modelLines = linesOfSection(models)
const agentLines = linesOfSection(agentTypes)
const stepLines = linesOfSection(steps)
const projectLines = linesOfSection(projectsUsage)
const accountLines = linesOfSection(accountsUsage)
const taskLines = linesOfSection(tasksUsage)

// The table by task holds the tasks with the most tokens and sorts inside them, so that a low share there
// always stands next to many tokens.
const maxTasks = 50
const topTaskLines = computed(() => taskLines.value.slice(0, maxTasks))
const moreTasks = computed(() => {
  const more = taskLines.value.length - topTaskLines.value.length
  return more > 0 ? t('usage.tasks.more', { count: format.number(more) }, more) : ''
})

const sums = computed(() => total.totals.value?.sums ?? emptySums)
const merged = computed(() => total.totals.value?.merged ?? 0)
const previousShare = computed(() => total.previous.value?.totals.cache_share ?? null)
const empty = computed(() => usageIsEmpty(sums.value, merged.value))

function retry() {
  for (const section of sections) void section.refetch()
  for (const query of limits) void query.refetch()
}
</script>

<template>
  <ViewFrame
    :title="t('nav.usage')"
    :status="status"
    shape="charts"
    :error="mainError"
    :empty-title="t('usage.empty.title')"
    :empty-text="t('usage.empty.text')"
    @retry="retry"
  >
    <template #intro>
      <p>{{ t('usage.text') }}</p>
    </template>
    <template #filters>
      <FilterSelect v-model="presetValue" :label="t('usage.rangeLabel')" :options="presetOptions" />
      <template v-if="preset === 'custom'">
        <TextField v-model="from" type="date" :label="t('usage.from')" />
        <TextField v-model="to" type="date" :label="t('usage.to')" />
      </template>
      <FilterSelect v-model="projectValue" :label="t('usage.projectLabel')" :options="projectOptions" />
      <FilterSelect v-model="accountValue" :label="t('usage.accountLabel')" :options="accountOptions" />
      <FilterSelect v-model="sessions" :label="t('usage.sessions.label')" :options="sessionOptions" />
    </template>

    <div>
      <UiButton as-child variant="outline" size="sm">
        <NuxtLink :to="localePath('/usage/reviews')">{{ t('usage.reviewsLink') }}</NuxtLink>
      </UiButton>
    </div>

    <UiAlert v-if="!range" variant="destructive" role="alert">
      <UiAlertDescription>{{ t('usage.invalidRange') }}</UiAlertDescription>
    </UiAlert>

    <template v-else>
      <template v-if="sessions !== 'external'">
        <details>
          <summary class="cursor-pointer text-sm">{{ t('attribution.filters') }}</summary>
          <div class="grid gap-3 md:grid-cols-3">
            <TextField v-model="step" :label="t('attribution.step')" />
            <TextField v-model="provider" :label="t('attribution.provider')" />
            <TextField v-model="workflow" :label="t('attribution.workflow')" />
          </div>
        </details>
        <ViewState
          data-testid="attribution-state"
          :status="attributionStatus"
          :error="attribution.error.value"
          :error-title="t('attribution.unavailable')"
          @retry="attribution.refetch()"
        >
          <template #skeleton>
            <LoadingSkeleton shape="tiles" class="grid gap-4 sm:grid-cols-2">
              <div v-for="column in 2" :key="column" class="space-y-2">
                <UiSkeleton class="h-5 w-1/2" />
                <UiSkeleton class="h-8 w-1/3" />
                <UiSkeleton class="h-4 w-full" />
              </div>
            </LoadingSkeleton>
          </template>
          <UsageAttribution v-if="attribution.data.value" :summary="attribution.data.value" />
        </ViewState>
      </template>
      <p v-if="empty" class="text-sm text-muted-foreground" role="status">{{ t('usage.empty.range') }}</p>

      <div class="grid gap-4 2xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <UsageSummary
          :sums="sums"
          :previous-share="previousShare"
          :agents="agentLines"
          :status="sectionState(agentTypes)"
          :error="agentTypes.error.value"
          @retry="agentTypes.refetch()"
        />
        <UsageModelTable
          :models="modelLines"
          :status="sectionState(models)"
          :error="models.error.value"
          @retry="models.refetch()"
        />
      </div>

      <UsageTokensChart :range="range" :entries="total.entries.value" />

      <div class="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <UsageCostKinds :sums="sums" />
        <UsageCacheShareChart :range="range" :entries="total.entries.value" />
      </div>

      <UsageAverages
        :averages="total.averages.value"
        :failed="total.failedOrRepeated.value"
        :merged="merged"
        :changes="total.totals.value?.changes ?? null"
      />

      <UsageLimits
        :range="range"
        :preset="preset !== 'custom'"
        :now="now.getTime()"
        :accounts="accounts.data.value?.items ?? null"
        :accounts-error="accounts.status.value === 'error' ? accounts.error.value : undefined"
        :week="weekLimits.data.value ?? null"
        :five-hour="fiveHourLimits.data.value ?? null"
        :week-status="weekStatus"
        :five-hour-status="fiveHourStatus"
        :week-error="weekLimits.error.value"
        :five-hour-error="fiveHourLimits.error.value"
        :only="accountParam"
        @retry="retryLimit"
        @retry-accounts="accounts.refetch()"
      />

      <UsageAccounts
        :accounts="accounts.data.value?.items ?? null"
        :usage="accountLines"
        :accounts-error="accounts.status.value === 'error' ? accounts.error.value : undefined"
        :only="accountParam"
        :status="sectionState(accountsUsage)"
        :error="accountsUsage.error.value"
        @retry="accountsUsage.refetch()"
        @retry-accounts="accounts.refetch()"
      />

      <UsageExternal
        v-if="sessions !== 'runs'"
        :range="range"
        :account="accountParam"
        :project="projectParam"
      />

      <div class="flex flex-col gap-4">
        <UsageBarTable
          costs
          data-testid="usage-by-account"
          :title="t('usage.byAccount.title')"
          :text="t('usage.byAccount.text')"
          :caption="t('usage.byAccount.caption')"
          :name-header="t('usage.column.account')"
          :lines="accountLines"
          :empty-name="t('usage.noAccount')"
          :status="sectionState(accountsUsage)"
          :error="accountsUsage.error.value"
          @retry="accountsUsage.refetch()"
        />
        <UsageBarTable
          :title="t('usage.steps.title')"
          :text="t('usage.steps.text')"
          :caption="t('usage.steps.caption')"
          :name-header="t('usage.column.step')"
          :lines="stepLines"
          :empty-name="t('usage.noStep')"
          :status="sectionState(steps)"
          :error="steps.error.value"
          @retry="steps.refetch()"
        />
        <UsageBarTable
          merges
          :title="t('usage.projects.title')"
          :text="t('usage.projects.text')"
          :caption="t('usage.projects.caption')"
          :name-header="t('usage.column.project')"
          :lines="projectLines"
          :empty-name="t('usage.noProject')"
          :status="sectionState(projectsUsage)"
          :error="projectsUsage.error.value"
          @retry="projectsUsage.refetch()"
        />
        <UsageBarTable
          data-testid="usage-by-task"
          :title="t('usage.tasks.title')"
          :text="t('usage.tasks.text')"
          :caption="t('usage.tasks.caption')"
          :name-header="t('usage.column.task')"
          :lines="topTaskLines"
          :empty-name="t('usage.noTask')"
          :link="(key: string) => localePath(`/tasks/${key}`)"
          :note="moreTasks"
          :status="sectionState(tasksUsage)"
          :error="tasksUsage.error.value"
          @retry="tasksUsage.refetch()"
        />
      </div>
    </template>
  </ViewFrame>
</template>
