<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The history of the host of a runner: CPU, memory and disk over time, in a range of the person's choice.
const props = defineProps<{ runner: Schemas['Runner'] }>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const format = useFormat()

const range = ref<MetricsRange>(defaultMetricsRange)
const rangeValue = computed({
  get: () => range.value as string,
  set: (value: string) => {
    if (isMetricsRange(value)) range.value = value
  },
})
const rangeOptions = computed(() =>
  metricsRanges.map((value) => ({ value, label: t(`runner.metrics.range.${value}`) })),
)

// The query runs only while the dialog is open.
const query = useRunnerMetricsQuery(() => (open.value ? props.runner.id : null), range)
const view = computed(() => metricsChartView(query.data.value))
const status = computed<ViewStatus>(() => {
  const read = pickViewStatus(query.status.value, query.data.value ? 1 : 0)
  return read === 'content' && view.value.empty ? 'empty' : read
})

interface ChartSpec {
  key: 'cpu' | 'memory' | 'disk'
  title: string
  color: string
  points: ChartPoint[]
  top: number | undefined
  tick: (value: number) => string
}

const charts = computed<ChartSpec[]>(() => [
  {
    key: 'cpu',
    title: t('runner.metrics.cpu'),
    color: 'var(--chart-1)',
    points: view.value.cpu,
    top: 100,
    tick: (value) => format.percent(value),
  },
  {
    key: 'memory',
    title: t('runner.metrics.memory'),
    color: 'var(--chart-2)',
    points: view.value.memory,
    top: view.value.memoryTotalGb ?? undefined,
    tick: (value) => format.gigabytes(value),
  },
  {
    key: 'disk',
    title: t('runner.metrics.disk'),
    color: 'var(--chart-3)',
    points: view.value.disk,
    top: view.value.diskTotalGb ?? undefined,
    tick: (value) => format.gigabytes(value),
  },
])

const wide = computed(() => range.value === '1h' || range.value === '24h')
const locale = useI18n().locale
function tickX(at: number): string {
  return new Intl.DateTimeFormat(
    locale.value,
    wide.value ? { timeStyle: 'short' } : { dateStyle: 'short' },
  ).format(new Date(at))
}
const bucketSeconds = computed(() => query.data.value?.bucket_seconds ?? 600)

function summary(chart: ChartSpec): string {
  const last = chart.points.at(-1)
  return last
    ? t('runner.metrics.chartLabel', { title: chart.title, latest: chart.tick(last.y) })
    : chart.title
}
</script>

<template>
  <UiDialog v-model:open="open">
    <CustomDialogContent :close-label="t('dialog.close')" class="max-h-dvh overflow-y-auto sm:max-w-3xl">
      <UiDialogHeader>
        <UiDialogTitle>{{ t('runner.metrics.title', { name: runner.name }) }}</UiDialogTitle>
        <UiDialogDescription>{{ t('runner.metrics.description') }}</UiDialogDescription>
      </UiDialogHeader>

      <FilterSelect v-model="rangeValue" :label="t('runner.metrics.rangeLabel')" :options="rangeOptions" />

      <ViewState
        :status="status"
        :error="query.error.value"
        :error-title="t('runner.metrics.failed')"
        :empty-text="t('runner.metrics.empty')"
        shape="charts"
        :data-testid="status === 'empty' ? 'runner-metrics-empty' : undefined"
        @retry="query.refetch()"
      >
        <div class="flex flex-col gap-4" data-testid="runner-metrics-charts">
          <section v-for="chart in charts" :key="chart.key" :data-testid="`runner-metrics-${chart.key}`">
            <h3 class="mb-1 text-sm font-medium">{{ chart.title }}</h3>
            <div role="img" :aria-label="summary(chart)">
              <RunnerMetricsChart
                :points="chart.points"
                :top="chart.top ?? null"
                :bucket-seconds="bucketSeconds"
                :color="chart.color"
                :y-label="chart.tick"
                :x-label="tickX"
              />
            </div>
          </section>
        </div>
      </ViewState>
    </CustomDialogContent>
  </UiDialog>
</template>
