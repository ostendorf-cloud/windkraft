<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The view Hold-ups of the Activity page: what holds the work up. The graphs with the buckets of the range
// share one marked time.
const props = defineProps<{
  range: ActivityRange | null
  report: RunReportQuery
  now: Date
}>()

const { t, locale } = useI18n()
const format = useFormat()

const enabled = () => props.range !== null
const tasks = useTaskActivityQuery(() => props.report, enabled)
const reading = useActivityReadingQuery(() => ({ from: props.report.from, to: props.report.to }), enabled)
const resources = useResourceActivityQuery(() => props.report, enabled)
// The slots belong to all projects, so the runs next to them do too.
const live = useRunActivityQuery(
  () => ({ ...props.report, project: null, account: null, group: 'runner' as const }),
  enabled,
)
const runners = useRunnerListQuery()

watch(
  () => props.now,
  () => {
    if (!props.range) return
    for (const q of [tasks, reading, resources, live]) void q.refetch()
  },
)

const marked = ref<number | null>(null)
const mark = (at: number | null) => (marked.value = at)

const readingStatus = useViewState(reading, () => (reading.data.value ? 1 : 0))
const tasksStatus = useViewState(tasks, () => (tasks.data.value ? 1 : 0))
const liveStatus = useViewState(live, () => (live.data.value ? 1 : 0))
const resourcesStatus = useViewState(resources, () => (resources.data.value ? 1 : 0))
// A failed refresh keeps the graph and says nothing in the card.
const errorOf = (q: { data: { value: unknown }; error: { value: unknown } }) =>
  q.data.value ? undefined : q.error.value

const decimal = (value: number) =>
  new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }).format(value)
const timeFor = (bucket: string | undefined) => (at: number) => utcTime(locale.value, at, bucket === '1d')
const tickFor = (bucket: string | undefined) => (at: number) =>
  utcTickLines(locale.value, at, bucket === '1d')

// Open tasks by state.
const taskData = computed(() => tasks.data.value)
const taskBuckets = computed(() => (taskData.value ? taskSlots(taskData.value) : []))
const kinds = computed(() => taskKinds.map((k) => ({ ...k, label: t(`activity.kind.${k.key}`) })))
const reasonName = (reason: string) => {
  const key = reasonKey(reason)
  return key ? t(key) : reason
}
const reasons = (bucket: number) =>
  Object.entries(taskBuckets.value[bucket]?.other ?? {}).map(
    ([reason, average]) => `${reasonName(reason)}: ${decimal(average)}`,
  )
const taskTop = computed(() =>
  countTop(Math.max(0, ...taskBuckets.value.map((b) => Object.values(b.values).reduce((a, v) => a + v, 0)))),
)
const taskTime = computed(() => timeFor(taskData.value?.bucket))
const taskTick = computed(() => tickFor(taskData.value?.bucket))
function taskTip(bucket: number, key: string): string {
  const slot = taskBuckets.value[bucket]!
  return [
    taskTime.value(slot.at),
    `${t(`activity.kind.${key}`)}: ${decimal(slot.values[key] ?? 0)}`,
    ...(key === 'other' ? reasons(bucket) : []),
  ].join('\n')
}
const taskKnown = (i: number) => {
  const d = taskData.value
  const slot = taskBuckets.value[i]
  return !!d && !!slot && bucketRecorded(slot.at, d.bucket, d.recorded_from, props.now.getTime())
}
const taskColumns = computed(() => [
  {
    label: t('activity.tasks.otherReasons'),
    value: (i: number) => (taskKnown(i) ? reasons(i).join(', ') : t('activity.unknown')),
  },
])
// The zone of the answer is UTC when the server does not know the one of the browser.
const zone = viewerZone()
const utcDays = computed(() => !!taskData.value && taskData.value.time_zone !== zone)
const recordedSince = computed(() => {
  const at = taskData.value?.recorded_from
  if (!taskData.value) return ''
  if (!at) return t('activity.tasks.nothingRecorded')
  return Date.parse(at) > Date.parse(taskData.value.from)
    ? t('activity.tasks.recordedSince', { time: utcTime(locale.value, at) })
    : ''
})

// Waiting times.
const span = (seconds: number | null | undefined) =>
  seconds === null || seconds === undefined ? '–' : spanText(locale.value, seconds)
const waits = computed(() => {
  const d = taskData.value
  if (!d) return []
  const rows = (['runner', 'person', 'orchestrator'] as const).map((key) => {
    const w = d.waits[key]
    return {
      key,
      median: span(w.median_seconds),
      slow: span(w.slowest_tenth_seconds),
      count: format.number(w.count),
      open:
        w.open === 0
          ? format.number(0)
          : t('activity.waits.openSince', {
              count: format.number(w.open),
              age: span(w.oldest_open_seconds),
            }),
    }
  })
  return [
    ...rows,
    {
      key: 'startToDone',
      median: span(d.start_to_done.median_seconds),
      slow: span(d.start_to_done.slowest_tenth_seconds),
      count: format.number(d.start_to_done.count),
      open: '–',
    },
  ]
})
const waitColumns = ['median', 'slow', 'count', 'open'] as const

// Runs at the same time, with the recorded slots.
const liveData = computed(() => live.data.value)
const liveBuckets = computed(() => (liveData.value ? activitySlots(liveData.value) : []))
const liveSeries = computed(() =>
  activityGroups(liveData.value?.points ?? []).map((g) => ({
    key: g.key,
    color: g.color,
    label: g.key === otherKey ? t('activity.other') : g.label,
  })),
)
const slotLine = computed(() => {
  const data = resources.data.value
  const now = slotsToday(runners.items.value, props.report.runner ?? null)
  const values = data
    ? recordedSlots(
        data,
        liveBuckets.value.map((b) => b.at),
      )
    : []
  if (now === 0 && !values.some((v) => v)) return null
  return { values, label: t('activity.live.slots', { count: format.number(now) }) }
})
const slotColumns = computed(() => slotsColumns(slotLine.value, t, format.number))
const liveTop = computed(() =>
  countTop(
    Math.max(
      0,
      ...(slotLine.value?.values ?? []).map((v) => v ?? 0),
      ...liveBuckets.value.map((b) => b.average),
    ),
  ),
)
const liveTime = computed(() => timeFor(liveData.value?.bucket))
const liveTick = computed(() => tickFor(liveData.value?.bucket))
function liveTip(bucket: number, key: string): string {
  const slot = liveBuckets.value[bucket]!
  const name = liveSeries.value.find((s) => s.key === key)?.label ?? ''
  return `${liveTime.value(slot.at)}\n${name}: ${decimal(slot.values[key] ?? 0)}`
}

// CPU, memory and quota: three graphs, none with two scales.
const colored = (series: LineSeries[]) => series.map((s, i) => ({ ...s, color: `var(--series-${i + 1})` }))
const loads = computed(() => {
  const data = resources.data.value
  const of = (key: 'cpu' | 'memory' | 'quota') => {
    const lines = !data
      ? { buckets: [], series: [] }
      : key === 'quota'
        ? quotaLines(data)
        : runnerLines(data, key === 'cpu' ? 'cpu_percent' : 'memory_percent')
    const { shown, hidden } = chosenLines(lines.series, key === 'quota' ? 'least' : 'highest')
    return { key, buckets: lines.buckets, series: colored(shown), hidden }
  }
  return [of('cpu'), of('memory'), of('quota')]
})
const loadTime = computed(() => timeFor(resources.data.value?.bucket))
const loadTick = computed(() => tickFor(resources.data.value?.bucket))

// Opened and closed per day, which has other buckets and so no marker.
const days = computed(() => taskData.value?.days ?? [])
const daySeries = computed(() =>
  (['opened', 'done', 'canceled'] as const).map((key, i) => ({
    key,
    label: t(`activity.days.${key}`),
    color: `var(--series-${i + 1})`,
    values: days.value.map((d) => d[key]),
  })),
)
const dayBuckets = computed(() => days.value.map((d) => Date.parse(d.date)))
const dayTop = computed(() => countTop(Math.max(0, ...daySeries.value.flatMap((s) => s.values))))
const dayTime = (at: number) => utcTime(locale.value, at, true)
const dayTick = (at: number) => utcTickLines(locale.value, at, true)
</script>

<template>
  <ViewFrame
    :title="t('nav.activity')"
    status="content"
    :empty-title="t('activity.empty.title')"
    :empty-text="t('activity.empty.text')"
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

    <TasksToday :project="report.project" />

    <template v-if="range">
      <ActivityCard
        :title="t('activity.reading.title')"
        :text="t('activity.reading.text')"
        :follows="t('activity.follows.period')"
        :status="readingStatus"
        :error="errorOf(reading)"
        data-testid="activity-reading"
        @retry="reading.refetch()"
      >
        <ActivityReading :findings="reading.data.value?.findings ?? []" />
      </ActivityCard>

      <ActivityCard
        :title="t('activity.tasks.title')"
        :text="t('activity.tasks.text')"
        :follows="t('activity.follows.project')"
        :status="tasksStatus"
        :error="errorOf(tasks)"
        data-testid="activity-tasks"
        @retry="tasks.refetch()"
      >
        <p v-if="recordedSince" class="text-sm text-muted-foreground" role="status">{{ recordedSince }}</p>
        <p
          v-if="taskData && taskData.points.length === 0"
          class="text-sm text-muted-foreground"
          role="status"
        >
          {{ t('activity.tasks.empty') }}
        </p>
        <StackedBarsChart
          v-else
          name="activity-tasks"
          :buckets="taskBuckets"
          :series="kinds"
          :chart-label="t('activity.tasks.chartLabel')"
          :caption="t('activity.tasks.caption')"
          :time-label="taskTime"
          :tick-label="taskTick"
          :format="decimal"
          :format-tick="decimal"
          :top="taskTop"
          :tip="taskTip"
          :columns="taskColumns"
          :known="taskKnown"
          :marked="marked"
          @mark="mark"
        />
      </ActivityCard>

      <ActivityCard
        :title="t('activity.waits.title')"
        :text="t('activity.waits.text')"
        :follows="t('activity.follows.project')"
        :status="tasksStatus"
        :error="errorOf(tasks)"
        data-testid="activity-waits"
        @retry="tasks.refetch()"
      >
        <table class="w-full text-sm max-sm:block">
          <thead class="max-sm:sr-only">
            <tr class="text-left text-muted-foreground">
              <th scope="col" class="py-1 font-medium">{{ t('activity.waits.who') }}</th>
              <th v-for="c in waitColumns" :key="c" scope="col" class="py-1 font-medium">
                {{ t(`activity.waits.${c}`) }}
              </th>
            </tr>
          </thead>
          <tbody class="max-sm:block">
            <tr
              v-for="row in waits"
              :key="row.key"
              class="border-t max-sm:grid max-sm:grid-cols-2 max-sm:py-2"
            >
              <th scope="row" class="py-1 text-left font-medium max-sm:col-span-2">
                {{ t(`activity.waits.row.${row.key}`) }}
              </th>
              <td
                v-for="c in waitColumns"
                :key="c"
                class="py-1 tabular-nums"
                :data-testid="`wait-${row.key}-${c}`"
              >
                <span class="block text-xs text-muted-foreground sm:hidden" aria-hidden="true">{{
                  t(`activity.waits.${c}`)
                }}</span>
                {{ row[c] }}
              </td>
            </tr>
          </tbody>
        </table>
      </ActivityCard>

      <ActivityCard
        :title="t('activity.live.title')"
        :text="t('activity.live.slotsText')"
        :follows="t('activity.follows.runner')"
        :status="liveStatus"
        :error="errorOf(live)"
        data-testid="activity-slots"
        @retry="live.refetch()"
      >
        <StackedBarsChart
          name="activity-slots"
          :buckets="liveBuckets"
          :series="liveSeries"
          :chart-label="t('activity.live.slotsChartLabel')"
          :caption="t('activity.live.caption')"
          :time-label="liveTime"
          :tick-label="liveTick"
          :format="decimal"
          :format-tick="decimal"
          :top="liveTop"
          :line="slotLine"
          :tip="liveTip"
          :columns="slotColumns"
          :marked="marked"
          @mark="mark"
        />
      </ActivityCard>

      <ActivityCard
        v-for="load in loads"
        :key="load.key"
        :title="t(`activity.${load.key}.title`)"
        :text="t(`activity.${load.key}.text`)"
        :follows="t(load.key === 'quota' ? 'activity.follows.account' : 'activity.follows.runner')"
        :status="resourcesStatus"
        :error="errorOf(resources)"
        :data-testid="`activity-${load.key}`"
        @retry="resources.refetch()"
      >
        <p v-if="load.series.length === 0" class="text-sm text-muted-foreground" role="status">
          {{ t(`activity.${load.key}.empty`) }}
        </p>
        <template v-else>
          <LinesChart
            :name="`activity-${load.key}`"
            :buckets="load.buckets"
            :series="load.series"
            :chart-label="t(`activity.${load.key}.chartLabel`)"
            :caption="t(`activity.${load.key}.title`)"
            :time-label="loadTime"
            :tick-label="loadTick"
            :format="format.percent"
            :top="100"
            :marked="marked"
            interactive
            @mark="mark"
          />
          <p v-if="load.hidden > 0" class="text-sm text-muted-foreground">
            {{ t(`activity.${load.key}.hidden`, { count: format.number(load.hidden) }, load.hidden) }}
          </p>
        </template>
      </ActivityCard>

      <ActivityCard
        :title="t('activity.days.title')"
        :text="t('activity.days.text')"
        :follows="t('activity.follows.project')"
        :status="tasksStatus"
        :error="errorOf(tasks)"
        data-testid="activity-days"
        @retry="tasks.refetch()"
      >
        <p v-if="utcDays" class="text-sm text-muted-foreground" role="status" data-testid="days-utc">
          {{ t('activity.utcDays', { zone }) }}
        </p>
        <LinesChart
          name="activity-days"
          :buckets="dayBuckets"
          :series="daySeries"
          :chart-label="t('activity.days.chartLabel')"
          :caption="t('activity.days.title')"
          :time-label="dayTime"
          :tick-label="dayTick"
          :format="format.number"
          :top="dayTop"
        />
      </ActivityCard>
    </template>
  </ViewFrame>
</template>
