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
const filters = computed<UsageFilters>(() => ({ project: projectParam.value, account: accountParam.value }))

const total = useUsageSection(range, filters, '')
const models = useUsageSection(range, filters, 'model')
const agentTypes = useUsageSection(range, filters, 'agent_type')
const steps = useUsageSection(range, filters, 'step')
const projectsUsage = useUsageSection(range, filters, 'project')
const accountsUsage = useUsageSection(range, filters, 'account')
const sections = [total, models, agentTypes, steps, projectsUsage, accountsUsage]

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
const weekStatus = useViewState(weekLimits, () => (weekLimits.data.value ? 1 : 0))
const fiveHourStatus = useViewState(fiveHourLimits, () => (fiveHourLimits.data.value ? 1 : 0))
function retryLimit(window: LimitWindowName) {
  void (window === 'week' ? weekLimits : fiveHourLimits).refetch()
}
const mainError = computed(() => total.error.value)

const modelLines = computed(() => byModel(models.entries.value))
const agentLines = computed(() => byAgentType(agentTypes.entries.value))
const stepLines = computed(() => byStep(steps.entries.value))
const projectLines = computed(() => byProject(projectsUsage.entries.value))
const accountLines = computed(() => byAccount(accountsUsage.entries.value))

const sums = computed(() => total.totals.value?.sums ?? emptySums)
const merged = computed(() => total.totals.value?.merged ?? 0)
const yieldTokens = computed(() => yieldPerMerge(tokensOf(sums.value), merged.value))
const changes = computed(() => total.totals.value?.changes ?? null)
const lineTokens = computed(() =>
  changes.value ? yieldPerLine(changes.value.tokens, changedLines(changes.value)) : null,
)
const empty = computed(() => sums.value.runs === 0 && merged.value === 0)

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
      <p v-if="empty" class="text-sm text-muted-foreground" role="status">{{ t('usage.empty.range') }}</p>

      <div class="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <UsageSummary
          :sums="sums"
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

      <UiCard class="min-w-0" data-testid="usage-yield">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('usage.yield.title') }}</h2>
          <UiCardDescription>{{ t('usage.yield.text') }}</UiCardDescription>
        </UiCardHeader>
        <UiCardContent>
          <p v-if="yieldTokens === null" class="text-sm text-muted-foreground">{{ t('usage.yield.none') }}</p>
          <p v-else class="text-2xl font-semibold tabular-nums">
            {{
              t('usage.yield.value', { tokens: format.number(yieldTokens), merged: format.number(merged) })
            }}
          </p>
          <div v-if="merged > 0 && changes" class="mt-4 flex flex-col gap-1">
            <p v-if="changes.tasks === 0" class="text-sm text-muted-foreground">
              {{ t('usage.yield.line.none') }}
            </p>
            <template v-else>
              <p v-if="lineTokens === null" class="text-sm text-muted-foreground">
                {{ t('usage.yield.line.noLines') }}
              </p>
              <p v-else class="text-2xl font-semibold tabular-nums">
                {{ t('usage.yield.line.value', { tokens: format.number(lineTokens) }) }}
              </p>
              <p class="text-sm tabular-nums">
                {{
                  t('usage.yield.line.counted', {
                    lines: format.number(changedLines(changes)),
                    tasks: format.number(changes.tasks),
                    merged: format.number(merged),
                  })
                }}
              </p>
              <p class="text-sm text-muted-foreground">{{ t('usage.yield.line.text') }}</p>
            </template>
          </div>
        </UiCardContent>
      </UiCard>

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

      <div class="flex flex-col gap-4">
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
      </div>
    </template>
  </ViewFrame>
</template>
