<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t, locale } = useI18n()
const format = useFormat()
useHead({ title: () => t('nav.activity') })

// The range, the filters and the split live in the URL, so that a reload and a shared link show the same page.
const now = ref(new Date())
const defaultDay = isoDay(now.value)
const rangeParam = useQueryParam('range')
const fromParam = useQueryParam('from')
const toParam = useQueryParam('to')
const projectParam = useQueryParam('project')
const accountParam = useQueryParam('account')
const runnerParam = useQueryParam('runner')
const byParam = useQueryParam('by')

const preset = computed<ActivityPreset>(() =>
  isActivityPreset(rangeParam.value) ? rangeParam.value : defaultActivityPreset,
)
const presetValue = computed({
  get: () => preset.value as string,
  set: (value: string) => {
    now.value = new Date()
    rangeParam.value = value === defaultActivityPreset ? null : value
  },
})
const from = computed({
  get: () => fromParam.value ?? defaultDay,
  set: (value: string) => (fromParam.value = value === defaultDay ? null : value),
})
const to = computed({
  get: () => toParam.value ?? defaultDay,
  set: (value: string) => (toParam.value = value === defaultDay ? null : value),
})
const projectValue = computed({
  get: () => projectParam.value ?? '',
  set: (value: string) => (projectParam.value = value || null),
})
const accountValue = computed({
  get: () => accountParam.value ?? '',
  set: (value: string) => (accountParam.value = value || null),
})
const runnerValue = computed({
  get: () => runnerParam.value ?? '',
  set: (value: string) => (runnerParam.value = value || null),
})
const group = computed<RunGroupBy>(() => (isRunGroup(byParam.value) ? byParam.value : 'runner'))
const setGroup = (value: RunGroupBy) => (byParam.value = value === 'runner' ? null : value)

const range = computed<ActivityRange | null>(() =>
  preset.value === 'custom'
    ? activityRange({ from: from.value, to: to.value }, now.value)
    : activityRange({ preset: preset.value }, now.value),
)
const report = computed(() => ({
  ...(range.value ?? { from: '', to: '', bucket: '1h' as const }),
  project: projectParam.value,
  account: accountParam.value,
  runner: runnerParam.value,
}))

const activity = useRunActivityQuery(
  () => ({ ...report.value, group: group.value }),
  () => range.value !== null,
)
const endings = useRunEndingsQuery(report, () => range.value !== null)

// A live run grows without an event, so the page moves on and reads the activity again every minute.
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => {
    now.value = new Date()
    if (range.value) void activity.refetch()
  }, 60_000)
})
onUnmounted(() => clearInterval(timer))

const projects = useProjectListQuery(false)
const accounts = useProviderAccountsQuery()
const runners = useRunnerListQuery()

const presetOptions = computed(() =>
  activityPresets.map((value) => ({ value, label: t(`activity.range.${value}`) })),
)
const projectOptions = computed(() => [
  { value: '', label: t('activity.allProjects') },
  ...projects.items.value.map((p) => ({ value: p.id, label: p.name })),
])
const accountOptions = computed(() => [
  { value: '', label: t('activity.allAccounts') },
  ...(accounts.data.value?.items ?? []).map((a) => ({ value: a.name, label: a.name })),
])
const runnerOptions = computed(() => [
  { value: '', label: t('activity.allRunners') },
  ...runners.items.value.map((r) => ({ value: r.id, label: r.name })),
])

const data = computed(() => activity.data.value)
const ended = computed(() => endings.data.value)

const status = computed<ViewStatus>(() => {
  if (!range.value) return 'content'
  if (data.value || ended.value) return 'content'
  if (activity.status.value === 'error' && endings.status.value === 'error') return 'error'
  if (activity.status.value === 'pending' || endings.status.value === 'pending') return 'loading'
  return 'content'
})
const partial = computed(() => activity.status.value === 'error' || endings.status.value === 'error')
function retry() {
  void activity.refetch()
  void endings.refetch()
}

const dayBuckets = computed(() => range.value?.bucket === '1d')
function timeLabel(at: number): string {
  return new Intl.DateTimeFormat(
    locale.value,
    dayBuckets.value
      ? { dateStyle: 'short', timeZone: 'UTC' }
      : { dateStyle: 'short', timeStyle: 'short', timeZone: 'UTC' },
  ).format(new Date(at))
}
const decimal = (value: number) =>
  new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }).format(value)

// The group of the answer on the screen, which trails the switch while the next one loads.
function groupName(key: string, label: string): string {
  if (key === otherKey) return t('activity.other')
  if (data.value?.group_by === 'step' && key === '@chat') return t('activity.chat')
  if (data.value?.group_by === 'step' && key === '@sort') return t('activity.sorting')
  return label || t('activity.noAccount')
}
const groups = computed(() =>
  activityGroups(data.value?.points ?? []).map((g) => ({
    key: g.key,
    color: g.color,
    label: groupName(g.key, g.label),
  })),
)
const slots = computed(() => (range.value && data.value ? activitySlots(range.value, data.value) : []))
const peak = computed(() => Math.max(0, ...slots.value.map((s) => s.peak)))

// The slots belong to all projects and accounts, so a filter on one of them hides the line.
const line = computed(() => {
  if (projectParam.value || accountParam.value) return null
  const count = slotsToday(runners.items.value, runnerParam.value)
  return count > 0 ? { value: count, label: t('activity.live.slots', { count }) } : null
})
const liveTop = computed(() =>
  countTop(Math.max(line.value?.value ?? 0, ...slots.value.map((s) => s.average))),
)
function liveTip(bucket: number, key: string): string {
  const slot = slots.value[bucket]!
  const name = groups.value.find((g) => g.key === key)?.label ?? ''
  const values = { name, average: decimal(slot.values[key] ?? 0), peak: slot.peaks[key] ?? 0 }
  return [
    timeLabel(slot.at),
    t(key === otherKey ? 'activity.live.tipFolded' : 'activity.live.tipGroup', values),
    t('activity.live.tipAll', { average: decimal(slot.average), peak: slot.peak }),
  ].join('\n')
}
const liveColumns = computed(() => [
  { label: t('activity.live.average'), value: (i: number) => decimal(slots.value[i]?.average ?? 0) },
  { label: t('activity.live.peak'), value: (i: number) => format.number(slots.value[i]?.peak ?? 0) },
])

const endingTotal = computed(() => {
  const totals = ended.value?.totals
  return totals ? endingSeries.reduce((sum, s) => sum + totals[s.field], 0) : 0
})
const endingChart = computed(() =>
  endingSeries.map((s) => {
    const label = t(`activity.endings.${s.key}`)
    return {
      key: s.key,
      color: s.color,
      label,
      legend: t('activity.endings.legend', {
        name: label,
        count: format.number(ended.value?.totals[s.field] ?? 0),
      }),
    }
  }),
)
const ends = computed(() => (range.value && ended.value ? endingSlots(range.value, ended.value.points) : []))
const endingsTop = computed(() =>
  countTop(Math.max(0, ...ends.value.map((b) => Object.values(b.values).reduce((a, v) => a + v, 0)))),
)
function endingTip(bucket: number, key: string): string {
  const slot = ends.value[bucket]!
  return [
    timeLabel(slot.at),
    t('activity.endings.tip', {
      name: t(`activity.endings.${key}`),
      count: format.number(slot.values[key] ?? 0),
    }),
  ].join('\n')
}
</script>

<template>
  <ViewFrame
    :title="t('nav.activity')"
    :status="status"
    :error="activity.error.value"
    :empty-title="t('activity.empty.title')"
    :empty-text="t('activity.empty.text')"
    @retry="retry"
  >
    <template #filters>
      <FilterSelect v-model="presetValue" :label="t('activity.rangeLabel')" :options="presetOptions" />
      <template v-if="preset === 'custom'">
        <TextField v-model="from" type="date" :label="t('activity.from')" />
        <TextField v-model="to" type="date" :label="t('activity.to')" />
      </template>
      <FilterSelect v-model="projectValue" :label="t('activity.projectLabel')" :options="projectOptions" />
      <FilterSelect v-model="accountValue" :label="t('activity.accountLabel')" :options="accountOptions" />
      <FilterSelect v-model="runnerValue" :label="t('activity.runnerLabel')" :options="runnerOptions" />
    </template>

    <p class="max-w-3xl text-sm text-muted-foreground">{{ t('activity.text') }}</p>

    <UiAlert v-if="!range" variant="destructive" role="alert">
      <UiAlertDescription>{{ t('activity.invalidRange') }}</UiAlertDescription>
    </UiAlert>

    <template v-else>
      <RunTimeoutsAlert
        v-if="ended && ended.totals.timeout > 0"
        :total="ended.totals.timeout"
        :runs="ended.timeouts"
      />
      <UiAlert v-if="partial" variant="destructive" role="alert">
        <UiAlertDescription>
          <p>{{ t('activity.partial') }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="retry">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>

      <UiCard class="min-w-0" data-testid="activity-live">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('activity.live.title') }}</h2>
          <UiCardDescription>{{ t('activity.live.text') }}</UiCardDescription>
        </UiCardHeader>
        <UiCardContent class="flex flex-col gap-3">
          <div role="group" :aria-label="t('activity.live.split')" class="flex flex-wrap items-center gap-2">
            <span class="text-sm text-muted-foreground" aria-hidden="true">{{
              t('activity.live.split')
            }}</span>
            <UiButton
              v-for="value in runGroups"
              :key="value"
              size="sm"
              :variant="group === value ? 'default' : 'outline'"
              :aria-pressed="group === value"
              @click="setGroup(value)"
              >{{ t(`activity.live.by.${value}`) }}</UiButton
            >
          </div>
          <template v-if="data">
            <p v-if="data.points.length === 0" class="text-sm text-muted-foreground" role="status">
              {{ t('activity.empty.live') }}
            </p>
            <StackedBarsChart
              v-else
              name="activity-live"
              :buckets="slots"
              :series="groups"
              :chart-label="t('activity.live.chartLabel', { peak })"
              :caption="t('activity.live.caption')"
              :time-label="timeLabel"
              :format="decimal"
              :format-tick="decimal"
              :top="liveTop"
              :line="line"
              :tip="liveTip"
              :columns="liveColumns"
            />
          </template>
          <UiSkeleton v-else-if="activity.status.value === 'pending'" class="h-48" />
        </UiCardContent>
      </UiCard>

      <UiCard class="min-w-0" data-testid="activity-endings">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('activity.endings.title') }}</h2>
          <UiCardDescription>{{ t('activity.endings.text') }}</UiCardDescription>
        </UiCardHeader>
        <UiCardContent class="flex flex-col gap-3">
          <template v-if="ended">
            <p v-if="endingTotal === 0" class="text-sm text-muted-foreground" role="status">
              {{ t('activity.empty.ended') }}
            </p>
            <StackedBarsChart
              v-else
              name="activity-endings"
              :buckets="ends"
              :series="endingChart"
              :chart-label="t('activity.endings.chartLabel', { count: format.number(endingTotal) })"
              :caption="t('activity.endings.caption')"
              :time-label="timeLabel"
              :format="format.number"
              :format-tick="format.number"
              :top="endingsTop"
              :tip="endingTip"
            />
          </template>
          <UiSkeleton v-else-if="endings.status.value === 'pending'" class="h-48" />
        </UiCardContent>
      </UiCard>
    </template>
  </ViewFrame>
</template>
