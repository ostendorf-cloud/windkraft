<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One runner: its state, the latest numbers of its host, their history and the runs that are live on it.
const props = defineProps<{
  runner: Schemas['Runner']
  runs: LiveRun[]
  range: OverviewRange
  compact: boolean
}>()

// A run that belongs to no task has no page: its link is the session.
const runPath: Record<LiveRun['kind'], string> = {
  task: 'tasks',
  chat: 'sessions',
  sort: 'sessions',
  orchestrator: 'sessions',
  review: 'sessions',
}

const { t, locale } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

const line = computed(() => metricsLineView(props.runner.metrics))
const unknown = computed(() => t('runners.metrics.unknown'))
function orDash<T>(value: T | null | undefined, show: (v: T) => string): string {
  return value === null || value === undefined ? unknown.value : show(value)
}

const stateLabel = computed(() => {
  const pause = pauseView(props.runner)
  if (pause) return t(`runners.state.${pause.badge}`)
  return props.runner.connected ? t('runners.state.connected') : t('runners.state.disconnected')
})
const outsideUntil = computed(() => pauseView(props.runner)?.until ?? null)
const stateVariant = computed(() => {
  if (pauseView(props.runner)) return 'outline'
  return props.runner.connected ? 'secondary' : 'destructive'
})

// The history is read only while the charts show.
const history = useRunnerMetricsQuery(
  () => (props.compact ? null : props.runner.id),
  () => metricsRangeOf(props.range),
)
const view = computed(() => metricsChartView(history.data.value))
const historyStatus = useViewState(history, () => (history.data.value ? 1 : 0))
const bucketSeconds = computed(() => history.data.value?.bucket_seconds ?? 600)
const wide = computed(() => props.range === '1h' || props.range === '24h')
function tickX(at: number): string {
  return new Intl.DateTimeFormat(
    locale.value,
    wide.value ? { timeStyle: 'short' } : { dateStyle: 'short' },
  ).format(new Date(at))
}
const cpuLabel = computed(() => {
  const last = view.value.cpu.at(-1)
  return t('overview.hosts.history', {
    name: props.runner.name,
    cpu: last ? format.percent(last.y) : unknown.value,
  })
})

const label = useEnumLabel()

// A program without slots runs nothing here, so its account does not matter on this card.
const used = computed(() => props.runner.capacity.filter((item) => item.slots > 0))
</script>

<template>
  <UiCard data-testid="overview-host">
    <UiCardHeader>
      <h3 class="flex flex-wrap items-center gap-2 leading-none font-semibold">
        {{ runner.name }}
        <UiBadge :variant="stateVariant">{{ stateLabel }}</UiBadge>
      </h3>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-4">
      <p v-if="outsideUntil" class="text-sm wrap-anywhere">
        {{ t('runners.outside.again', { time: format.dayTime(outsideUntil) }) }}
      </p>
      <RunnerAccounts v-if="used.length > 0" :capacity="used" />
      <dl v-if="line" class="grid grid-cols-3 gap-2 text-sm">
        <div>
          <dt class="text-muted-foreground">{{ t('overview.hosts.cpu') }}</dt>
          <dd class="tabular-nums">{{ orDash(line.cpuPercent, format.percent) }}</dd>
        </div>
        <div>
          <dt class="text-muted-foreground">{{ t('overview.hosts.memory') }}</dt>
          <dd class="tabular-nums">
            {{ orDash(line.memoryUsedGb, format.gigabytes) }} /
            {{ orDash(line.memoryTotalGb, format.gigabytes) }}
          </dd>
        </div>
        <div>
          <dt class="text-muted-foreground">{{ t('overview.hosts.disk') }}</dt>
          <dd class="tabular-nums">
            {{ orDash(line.diskUsedGb, format.gigabytes) }} / {{ orDash(line.diskTotalGb, format.gigabytes) }}
          </dd>
        </div>
      </dl>
      <p v-else class="text-sm text-muted-foreground">{{ t('overview.hosts.noMetrics') }}</p>

      <ViewState
        v-if="!compact && (historyStatus !== 'content' || !view.empty)"
        :status="historyStatus"
        :error="historyStatus === 'error' ? history.error.value : undefined"
        :error-title="t('runner.metrics.failed')"
        shape="chart"
        @retry="history.refetch()"
      >
        <div role="img" :aria-label="cpuLabel" data-testid="overview-host-chart">
          <RunnerMetricsChart
            :points="view.cpu"
            :top="100"
            :bucket-seconds="bucketSeconds"
            color="var(--chart-1)"
            :y-label="format.percent"
            :x-label="tickX"
          />
        </div>
      </ViewState>

      <div>
        <h4 class="mb-2 text-sm font-medium">{{ t('overview.hosts.runs') }}</h4>
        <p v-if="runs.length === 0" class="text-sm text-muted-foreground">{{ t('overview.hosts.noRuns') }}</p>
        <ul v-else class="flex flex-col gap-2">
          <li v-for="run in runs" :key="run.sessionId">
            <UiItem as-child variant="outline" size="sm">
              <NuxtLink :to="localePath(`/${runPath[run.kind]}/${run.targetId}`)">
                <UiItemContent class="min-w-0">
                  <UiItemTitle class="w-full min-w-0 items-start">
                    <span v-if="run.number !== null" class="shrink-0 tabular-nums text-muted-foreground"
                      >#{{ run.number }}</span
                    >
                    <span class="min-w-0 wrap-anywhere">{{
                      run.kind === 'sort'
                        ? t('overview.hosts.sorting')
                        : run.kind === 'orchestrator'
                          ? t('orchestrator.name')
                          : run.kind === 'review'
                            ? t('session.usageReview')
                            : run.kind === 'chat'
                              ? t('session.earlierChat')
                              : run.title
                    }}</span>
                  </UiItemTitle>
                  <UiItemDescription class="line-clamp-none wrap-anywhere">
                    <template v-if="run.projects.length">{{ sessionProjects(run) }} · </template>
                    {{
                      t('overview.hosts.runLine', {
                        step: run.stepName,
                        agent: run.agentType,
                        time: format.relative(run.startedAt),
                      })
                    }}
                  </UiItemDescription>
                </UiItemContent>
                <UiItemActions class="shrink-0">
                  <UiBadge variant="secondary">{{ label('run.state', run.state) }}</UiBadge>
                </UiItemActions>
              </NuxtLink>
            </UiItem>
          </li>
        </ul>
      </div>
    </UiCardContent>
  </UiCard>
</template>
