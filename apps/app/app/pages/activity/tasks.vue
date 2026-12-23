<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The tasks behind one number of the view "Results". The address names the number, the period and the
// filters.
const { t, te } = useI18n()
const route = useRoute()
const localePath = useLocalePath()
const format = useFormat()
const enumLabel = useEnumLabel()
useHead({ title: () => t('activity.behind.title') })

const { range, report } = useActivityFilters()
const split = useQueryParam('split')
const metricParam = useQueryParam('metric')
const key = useQueryParam('key')
const reason = useQueryParam('reason')
const check = useQueryParam('check')
const onRunner = useQueryParam('on_runner')
const runners = useRunnerListQuery()

const metric = computed(() => (isStatisticsMetric(metricParam.value) ? metricParam.value : null))
const tasks = useStatisticsTasksQuery(
  () => ({
    ...report.value,
    runner: onRunner.value ?? report.value.runner,
    group: statisticsGroup(split.value),
    metric: metric.value ?? 'returned',
    key: key.value ?? undefined,
    reason: reason.value ?? undefined,
    check: check.value ?? undefined,
  }),
  () => metric.value !== null && range.value !== null,
)
const items = computed(() => tasks.data.value?.items ?? [])
const status = computed<ViewStatus>(() =>
  metric.value === null || range.value === null
    ? 'empty'
    : pickViewStatus(tasks.status.value, items.value.length),
)

/** What the list is narrowed to, in words. */
const narrowed = computed(() => {
  const parts: string[] = []
  const value = reason.value
  if (value) {
    const families = {
      returned: 'activity.results.returnReason',
      failed: 'activity.results.failureReason',
    } as const
    const family = families[metric.value as keyof typeof families]
    if (family) parts.push(enumLabel(family, value))
    else if (te(`activity.behind.reason.${value}`)) parts.push(t(`activity.behind.reason.${value}`))
  }
  if (check.value) parts.push(check.value)
  const runner = runners.items.value.find((r) => r.id === onRunner.value)
  if (runner) parts.push(runner.name)
  return parts.join(' · ')
})

function describe(task: Schemas['StatisticsTask']): string {
  const counted = metric.value === 'rounds' ? 'activity.behind.rounds' : 'activity.behind.times'
  return [
    task.project_name,
    enumLabel('task.state', task.state),
    t(counted, { count: task.count }, task.count),
    format.dateTime(task.last_at),
  ].join(' · ')
}

const back = computed(() => ({ path: localePath('/activity'), query: statisticsBackQuery(route.query) }))
</script>

<template>
  <ViewFrame
    :title="t('activity.behind.title')"
    :status="status"
    :error="tasks.error.value"
    :empty-title="t('activity.behind.empty.title')"
    :empty-text="t('activity.behind.empty.text')"
    @retry="tasks.refetch()"
  >
    <template #switch>
      <NuxtLink :to="back" class="self-start text-sm text-primary underline underline-offset-4">
        {{ t('activity.behind.back') }}
      </NuxtLink>
    </template>
    <template #empty-action>
      <UiButton as-child variant="outline">
        <NuxtLink :to="back">{{ t('activity.behind.back') }}</NuxtLink>
      </UiButton>
    </template>

    <template v-if="tasks.data.value && metric">
      <p class="text-sm wrap-anywhere text-muted-foreground">
        {{ t(`activity.behind.metric.${metric}`) }}<template v-if="narrowed"> · {{ narrowed }}</template>
      </p>
      <p class="text-sm text-muted-foreground" role="status">
        {{
          t('activity.behind.count', {
            tasks: format.number(tasks.data.value.tasks),
            listed: format.number(items.length),
          })
        }}
      </p>
      <ul class="flex flex-col divide-y rounded-md border" data-testid="statistics-tasks">
        <li v-for="task in items" :key="task.id" class="flex min-w-0 flex-col gap-1 p-3 text-sm">
          <NuxtLink
            :to="localePath(`/tasks/${task.id}`)"
            class="font-medium wrap-anywhere text-primary underline underline-offset-4"
          >
            #{{ task.number }} {{ task.title }}
          </NuxtLink>
          <p class="wrap-anywhere text-muted-foreground">{{ describe(task) }}</p>
        </li>
      </ul>
    </template>
  </ViewFrame>
</template>
