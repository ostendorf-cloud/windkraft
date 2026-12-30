<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// What a task used so far: the estimated cost, the tokens and the run time in total and per step, and the
// limits of the task with what it used against each. The limits come with the task, the sums with their own read.
const props = defineProps<{
  taskId: string
  limits: Schemas['TaskLimitsEffective'] | null | undefined
  level: 'h2' | 'h3'
}>()

const { t } = useI18n()
const format = useFormat()
const id = computed(() => props.taskId)
const usage = useTaskUsageQuery(id)

const rows = computed(() =>
  (usage.data.value?.steps ?? []).filter((step) => step.sums.runs > 0 || step.live_runs > 0),
)
const total = computed(() => usage.data.value?.total)
// The sums are there once read; a task without a run has no row, also when a refresh failed after that.
const status = computed<ViewStatus>(() =>
  pickViewStatus(usage.data.value ? 'success' : usage.status.value, rows.value.length),
)

const limitLines = computed(() => {
  const limits = props.limits ?? usage.data.value?.limits_effective
  if (!limits) return []
  const lines: { key: string; text: string; reached: boolean }[] = []
  if (limits.used_tokens != null && limits.tokens != null)
    lines.push({
      key: 'tokens',
      text: t('limits.total', {
        used: format.number(limits.used_tokens),
        allowed: limits.tokens === 0 ? t('limits.off') : format.number(limits.tokens),
      }),
      reached: limits.tokens > 0 && limits.used_tokens >= limits.tokens,
    })
  if (limits.runs !== null)
    lines.push({
      key: 'runs',
      text: t('task.usage.limit.runs', {
        used: format.number(limits.used_runs),
        allowed: format.number(limits.runs),
      }),
      reached: limits.used_runs >= limits.runs,
    })
  if (limits.cost_usd !== null)
    lines.push({
      key: 'cost',
      text: t('task.usage.limit.cost', {
        used: format.cost(limits.used_cost_usd),
        allowed: format.cost(limits.cost_usd),
      }),
      reached: limits.used_cost_usd >= limits.cost_usd,
    })
  if (limits.run_seconds !== null)
    lines.push({
      key: 'time',
      text: t('task.usage.limit.time', {
        used: format.duration(limits.used_run_seconds),
        allowed: format.duration(limits.run_seconds),
      }),
      reached: limits.used_run_seconds >= limits.run_seconds,
    })
  return lines
})

function tokens(sums: Schemas['UsageSums']): string {
  return t('task.usage.tokens', {
    input: format.number(sums.input_tokens),
    output: format.number(sums.output_tokens),
    cacheWrite: format.number(sums.cache_creation_tokens),
    cacheRead: format.number(sums.cache_read_tokens),
  })
}

function brief(step: Schemas['StepUsage']): string {
  if (!step.brief) return t('task.usage.unknown')
  const sizes = t('task.usage.brief', {
    average: format.bytes(step.brief.average_bytes),
    largest: format.bytes(step.brief.largest_bytes),
  })
  return withKnown(sizes, step.brief.runs, step.sums.runs)
}

// A value that not every ended run has says for how many it is known.
function withKnown(text: string, known: number, ended: number): string {
  const part = knownRuns(known, ended)
  return part ? t('task.usage.knownFor', { text, ...part }) : text
}

// One line each for the plugins and the used skills of the ended runs.
const nameLines = computed(() => {
  const data = usage.data.value
  if (!data) return []
  return (['plugins', 'skills'] as const).map((key) => {
    const value = data[key]
    if (!value) return { key, text: t(`task.usage.${key}Line`, { names: t('task.usage.unknown') }) }
    const names = value.names.length > 0 ? value.names.join(', ') : t('task.usage.noNames')
    const line = t(`task.usage.${key}Line`, { names })
    return { key, text: withKnown(line, value.runs, data.total.runs) }
  })
})

function cached(sums: Schemas['UsageSums']): string {
  return sums.cache_share === null ? t('usage.noValue') : format.ratio(sums.cache_share)
}

function cost(sums: Schemas['UsageSums']): string {
  const text = format.cost(sums.cost_usd)
  return sums.costed_requests < sums.requests
    ? t('usage.approxPartial', { cost: text })
    : t('usage.approx', { cost: text })
}
</script>

<template>
  <section class="flex flex-col gap-3" :aria-label="t('task.usage.title')" data-testid="task-usage">
    <component :is="level" class="text-sm font-semibold">{{ t('task.usage.title') }}</component>
    <ul v-if="limitLines.length > 0" class="flex flex-col gap-1 text-sm" data-testid="task-limits">
      <li
        v-for="line in limitLines"
        :key="line.key"
        class="tabular-nums"
        :class="line.reached ? 'text-destructive' : 'text-muted-foreground'"
      >
        {{ line.text }}
      </li>
    </ul>
    <p v-else class="text-sm text-muted-foreground">{{ t('task.usage.noLimits') }}</p>

    <ViewState
      :status="status"
      :error="usage.data.value ? undefined : usage.error.value"
      :empty-text="t('task.usage.none')"
      :count="1"
      @retry="usage.refetch()"
    >
      <UiTable>
        <UiTableCaption>{{ t('task.usage.caption') }}</UiTableCaption>
        <UiTableHeader>
          <UiTableRow>
            <UiTableHead>{{ t('task.usage.column.step') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('task.usage.column.runs') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('task.usage.column.runTime') }}</UiTableHead>
            <UiTableHead>{{ t('task.usage.column.tokens') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('task.usage.column.cacheShare') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('task.usage.column.cost') }}</UiTableHead>
            <UiTableHead>{{ t('task.usage.column.brief') }}</UiTableHead>
          </UiTableRow>
        </UiTableHeader>
        <UiTableBody>
          <UiTableRow v-for="step in rows" :key="step.step_key">
            <UiTableCell>{{ step.step_name }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{ format.number(step.sums.runs) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.duration(step.sums.run_seconds)
            }}</UiTableCell>
            <UiTableCell class="min-w-32 whitespace-normal tabular-nums">{{ tokens(step.sums) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{ cached(step.sums) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">
              {{ cost(step.sums) }}
              <span
                v-if="costIsEstimated(step.sums)"
                class="block text-xs whitespace-normal text-muted-foreground"
                >{{ t('usage.estimated') }}</span
              >
            </UiTableCell>
            <UiTableCell class="min-w-32 whitespace-normal tabular-nums">{{ brief(step) }}</UiTableCell>
          </UiTableRow>
        </UiTableBody>
        <UiTableFooter v-if="total">
          <UiTableRow>
            <UiTableCell class="font-semibold">{{ t('usage.totals') }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{ format.number(total.runs) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.duration(total.run_seconds)
            }}</UiTableCell>
            <UiTableCell class="min-w-32 whitespace-normal tabular-nums">{{ tokens(total) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{ cached(total) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">
              {{ cost(total) }}
              <span
                v-if="costIsEstimated(total)"
                class="block text-xs whitespace-normal text-muted-foreground"
                >{{ t('usage.estimated') }}</span
              >
            </UiTableCell>
            <UiTableCell />
          </UiTableRow>
        </UiTableFooter>
      </UiTable>
      <ul class="flex min-w-0 flex-col gap-1 text-sm" data-testid="task-run-names">
        <li v-for="line in nameLines" :key="line.key" class="wrap-anywhere">{{ line.text }}</li>
      </ul>
    </ViewState>
  </section>
</template>
