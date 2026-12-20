<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { VisAxis, VisLine, VisXYContainer } from '@unovis/vue'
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
const tickX = (value: number | Date) => {
  const at = new Date(value).toISOString()
  return wide.value
    ? new Intl.DateTimeFormat(undefined, { timeStyle: 'short' }).format(new Date(at))
    : new Intl.DateTimeFormat(undefined, { dateStyle: 'short' }).format(new Date(at))
}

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

      <UiAlert v-if="query.error.value" variant="destructive" role="alert">
        <UiAlertDescription>{{ t('runner.metrics.failed') }}</UiAlertDescription>
      </UiAlert>
      <p v-else-if="query.status.value === 'pending'" class="text-sm text-muted-foreground">
        {{ t('states.loading') }}
      </p>
      <p v-else-if="view.empty" class="text-sm text-muted-foreground" data-testid="runner-metrics-empty">
        {{ t('runner.metrics.empty') }}
      </p>
      <div v-else class="flex flex-col gap-4" data-testid="runner-metrics-charts">
        <section v-for="chart in charts" :key="chart.key" :data-testid="`runner-metrics-${chart.key}`">
          <h3 class="mb-1 text-sm font-medium">{{ chart.title }}</h3>
          <div role="img" :aria-label="summary(chart)">
            <UiChartContainer
              :config="{ value: { label: chart.title, color: chart.color } }"
              class="aspect-auto h-40"
            >
              <VisXYContainer
                :data="chart.points"
                :height="160"
                :y-domain="[0, chart.top ?? undefined]"
                :margin="{ top: 8, right: 8, bottom: 0, left: 0 }"
              >
                <VisLine :x="(d: ChartPoint) => d.x" :y="(d: ChartPoint) => d.y" :color="chart.color" />
                <VisAxis type="x" :tick-format="tickX" :num-ticks="5" :grid-line="false" />
                <VisAxis type="y" :tick-format="chart.tick" :num-ticks="4" />
              </VisXYContainer>
            </UiChartContainer>
          </div>
        </section>
      </div>
    </CustomDialogContent>
  </UiDialog>
</template>
