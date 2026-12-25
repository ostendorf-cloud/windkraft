<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The view Runs of the Activity page: the runs at the same time and how they ended.
const props = defineProps<{
  range: ActivityRange | null
  report: RunReportQuery
  now: Date
}>()

const { t, locale } = useI18n()
const format = useFormat()

const byParam = useQueryParam('by')
const group = computed<RunGroupBy>(() => (isRunGroup(byParam.value) ? byParam.value : 'runner'))
const setGroup = (value: RunGroupBy) => (byParam.value = value === 'runner' ? null : value)
const projectParam = useQueryParam('project')
const accountParam = useQueryParam('account')
const runnerParam = useQueryParam('runner')
const runners = useRunnerListQuery()

const activity = useRunActivityQuery(
  () => ({ ...props.report, group: group.value }),
  () => props.range !== null,
)
const endings = useRunEndingsQuery(
  () => props.report,
  () => props.range !== null,
)

// The slots belong to all projects and accounts, so a filter on one of them hides the line.
const slotsShown = computed(() => !projectParam.value && !accountParam.value)
const resources = useResourceActivityQuery(
  () => ({ ...props.report, account: null }),
  () => props.range !== null && slotsShown.value,
)
// A new minute reads the live runs again, also before a new bucket starts.
watch(
  () => props.now,
  () => {
    if (!props.range) return
    void activity.refetch()
    if (slotsShown.value) void resources.refetch()
  },
)

const data = computed(() => activity.data.value)
const ended = computed(() => endings.data.value)

const status = computed<ViewStatus>(() => {
  if (!props.range) return 'content'
  if (data.value || ended.value) return 'content'
  if (activity.status.value === 'error' && endings.status.value === 'error') return 'error'
  if (activity.status.value === 'pending' || endings.status.value === 'pending') return 'loading'
  return 'content'
})
// Each graph has its own states. The frame says why only when it has none to show.
const liveStatus = useViewState(activity, () => (data.value ? 1 : 0))
const endingsStatus = useViewState(endings, () => (ended.value ? 1 : 0))
function retry() {
  void activity.refetch()
  void endings.refetch()
}

// Each graph names its times by the bucket of the answer it draws.
const liveTime = (at: number) => utcTime(locale.value, at, data.value?.bucket === '1d')
const endingTime = (at: number) => utcTime(locale.value, at, ended.value?.bucket === '1d')
const liveTick = (at: number) => utcTickLines(locale.value, at, data.value?.bucket === '1d')
const endingTick = (at: number) => utcTickLines(locale.value, at, ended.value?.bucket === '1d')
const decimal = (value: number) =>
  new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }).format(value)

// The split of the answer on the screen, which trails the switch while the next one loads.
function groupName(key: string, label: string): string {
  if (key === otherKey) return t('activity.other')
  if (data.value?.group_by === 'step' && key === '@chat') return t('activity.chat')
  if (data.value?.group_by === 'step' && key === '@sort') return t('activity.sorting')
  if (data.value?.group_by === 'step' && key === '@orchestrator') return t('orchestrator.name')
  if (data.value?.group_by === 'step' && key === '@opinion') return t('activity.opinions')
  if (data.value?.group_by === 'step' && key === '@usage_review') return t('activity.usageReviews')
  return label || t('activity.noAccount')
}
const groups = computed(() =>
  activityGroups(data.value?.points ?? []).map((g) => ({
    key: g.key,
    color: g.color,
    label: groupName(g.key, g.label),
  })),
)
const slots = computed(() => (data.value ? activitySlots(data.value) : []))
const peak = computed(() => Math.max(0, ...slots.value.map((s) => s.peak)))

const line = computed(() => {
  if (!slotsShown.value) return null
  const recorded = resources.data.value
    ? recordedSlots(
        resources.data.value,
        slots.value.map((s) => s.at),
      )
    : []
  const now = slotsToday(runners.items.value, runnerParam.value)
  if (now === 0 && !recorded.some((v) => v)) return null
  return { values: recorded, label: t('activity.live.slots', { count: format.number(now) }) }
})
const liveTop = computed(() =>
  countTop(
    Math.max(0, ...(line.value?.values ?? []).map((v) => v ?? 0), ...slots.value.map((s) => s.average)),
  ),
)
function liveTip(bucket: number, key: string): string {
  const slot = slots.value[bucket]!
  const name = groups.value.find((g) => g.key === key)?.label ?? ''
  const values = { name, average: decimal(slot.values[key] ?? 0), peak: slot.peaks[key] ?? 0 }
  return [
    liveTime(slot.at),
    t(key === otherKey ? 'activity.live.tipFolded' : 'activity.live.tipGroup', values),
    t('activity.live.tipAll', { average: decimal(slot.average), peak: slot.peak }),
  ].join('\n')
}
const liveColumns = computed(() => [
  { label: t('activity.live.average'), value: (i: number) => decimal(slots.value[i]?.average ?? 0) },
  { label: t('activity.live.peak'), value: (i: number) => format.number(slots.value[i]?.peak ?? 0) },
  ...slotsColumns(line.value, t, format.number),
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
const ends = computed(() => (ended.value ? endingSlots(ended.value) : []))
const endingsTop = computed(() =>
  countTop(Math.max(0, ...ends.value.map((b) => Object.values(b.values).reduce((a, v) => a + v, 0)))),
)
function endingTip(bucket: number, key: string): string {
  const slot = ends.value[bucket]!
  return [
    endingTime(slot.at),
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
    :error="status === 'error' ? activity.error.value : undefined"
    shape="charts"
    :empty-title="t('activity.empty.title')"
    :empty-text="t('activity.empty.text')"
    @retry="retry"
  >
    <template #intro>
      <p>{{ t('activity.text') }}</p>
    </template>
    <template #filters>
      <slot name="filters" />
    </template>

    <UiAlert v-if="!range" variant="destructive" role="alert">
      <UiAlertDescription>{{ t('activity.invalidRange') }}</UiAlertDescription>
    </UiAlert>

    <template v-else>
      <RunTimeoutsAlert
        v-if="ended && ended.totals.timeout > 0"
        :total="ended.totals.timeout"
        :runs="ended.timeouts"
      />
      <ActivityCard
        :title="t('activity.live.title')"
        :text="t('activity.live.text')"
        :status="liveStatus"
        :error="data ? undefined : activity.error.value"
        data-testid="activity-live"
        @retry="activity.refetch()"
      >
        <template #above>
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
        </template>
        <p v-if="data?.points.length === 0" class="text-sm text-muted-foreground" role="status">
          {{ t('activity.empty.live') }}
        </p>
        <StackedBarsChart
          v-else
          name="activity-live"
          :buckets="slots"
          :series="groups"
          :chart-label="t('activity.live.chartLabel', { peak })"
          :caption="t('activity.live.caption')"
          :time-label="liveTime"
          :tick-label="liveTick"
          :format="decimal"
          :format-tick="decimal"
          :top="liveTop"
          :line="line"
          :tip="liveTip"
          :columns="liveColumns"
        />
      </ActivityCard>

      <ActivityCard
        :title="t('activity.endings.title')"
        :text="t('activity.endings.text')"
        :status="endingsStatus"
        :error="ended ? undefined : endings.error.value"
        data-testid="activity-endings"
        @retry="endings.refetch()"
      >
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
          :time-label="endingTime"
          :tick-label="endingTick"
          :format="format.number"
          :format-tick="format.number"
          :top="endingsTop"
          :tip="endingTip"
        />
      </ActivityCard>
    </template>
  </ViewFrame>
</template>
