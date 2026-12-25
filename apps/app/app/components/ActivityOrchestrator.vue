<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The view Orchestrator of the Activity page: what the orchestrator does and costs, and how long a person
// took to answer. It follows the range only: a turn spans all projects.
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{
  range: ActivityRange | null
  report: RunReportQuery
  now: Date
}>()

const { t } = useI18n()
const localePath = useLocalePath()
const format = useFormat()
const label = useEnumLabel()

const query = useOrchestratorActivityQuery(
  () => ({ from: props.range?.from ?? '', to: props.range?.to ?? '' }),
  () => props.range !== null,
)
const data = computed(() => query.data.value)

type Decisions = Schemas['OrchestratorActivityDecisions']
const decisionFields = ['alone', 'accepted', 'passed_on', 'declined', 'taken_back'] as const

const nothing = computed(
  () =>
    !!data.value &&
    data.value.turns.every((row) => row.turns === 0) &&
    data.value.decisions.every((row) => decisionFields.every((field) => row[field] === 0)) &&
    data.value.answers.total.count === 0,
)

const status = computed<ViewStatus>(() => {
  if (!props.range) return 'content'
  if (data.value) return nothing.value ? 'empty' : 'content'
  return query.status.value === 'error' ? 'error' : 'loading'
})

const turnColumns = computed(() =>
  ['turns', 'input', 'output', 'cacheRead', 'cacheWrite', 'cost'].map((key) =>
    t(`activity.orchestrator.turns.${key}`),
  ),
)
const turnRows = computed<StatisticsRow[]>(() =>
  (data.value?.turns ?? []).map((row) => {
    const kind = row.source === 'external' ? 'external' : row.stage
    const amount = (value: number | null, write: (value: number) => string) => ({
      text: value === null ? t('activity.orchestrator.notRecorded') : write(value),
    })
    const reported =
      row.runs > 0
        ? t(
            'activity.results.withUsage',
            { reported: format.number(row.runs_with_usage), runs: format.number(row.runs) },
            row.runs,
          )
        : undefined
    return {
      id: kind,
      name: t(`activity.orchestrator.turns.${kind}`),
      cells: [
        { text: format.number(row.turns) },
        amount(row.input_tokens, format.number),
        amount(row.output_tokens, format.number),
        amount(row.cache_read_tokens, format.number),
        amount(row.cache_creation_tokens, format.number),
        { ...amount(row.cost_usd, format.cost), note: reported },
      ],
    }
  }),
)

const decisionColumns = computed(() =>
  decisionFields.map((field) => t(`activity.orchestrator.decisions.${field}`)),
)
const decisionRows = computed<StatisticsRow[]>(() => {
  const rows = data.value?.decisions ?? []
  const cells = (value: (field: (typeof decisionFields)[number]) => number) =>
    decisionFields.map((field) => ({ text: format.number(value(field)) }))
  return [
    ...rows.map((row: Decisions) => ({
      id: row.key,
      name: label('orchestrator.key', row.key),
      note: t('activity.orchestrator.decisions.now', { mode: label('orchestrator.authority', row.mode) }),
      cells: cells((field) => row[field]),
    })),
    {
      id: 'total',
      name: t('activity.orchestrator.decisions.total'),
      total: true,
      cells: cells((field) => rows.reduce((sum, row) => sum + row[field], 0)),
    },
  ]
})

const answerColumns = computed(() =>
  ['median', 'slowestTenth', 'count'].map((key) => t(`activity.orchestrator.answers.${key}`)),
)
const answerRows = computed<StatisticsRow[]>(() => {
  const answers = data.value?.answers
  if (!answers) return []
  const time = (seconds: number | null | undefined) => ({
    text: seconds == null ? t('activity.orchestrator.answers.none') : format.duration(seconds),
  })
  return (['total', 'proposals', 'questions', 'passed_on'] as const).map((kind) => ({
    id: kind,
    name: t(`activity.orchestrator.answers.${kind}`),
    cells: [
      time(answers[kind].median_seconds),
      time(answers[kind].slowest_tenth_seconds),
      { text: format.number(answers[kind].count) },
    ],
  }))
})

const authorityLink = computed(() => ({ path: localePath('/settings'), hash: '#orchestrator-authority' }))
</script>

<template>
  <ViewFrame
    :title="t('nav.activity')"
    :status="status"
    shape="charts"
    :error="query.error.value"
    :empty-title="t('activity.orchestrator.empty.title')"
    :empty-text="t('activity.orchestrator.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <slot name="filters" />
    </template>
    <template #intro>
      <p>{{ t('activity.orchestrator.text') }}</p>
    </template>

    <UiAlert v-if="!range" variant="destructive" role="alert">
      <UiAlertDescription>{{ t('activity.invalidRange') }}</UiAlertDescription>
    </UiAlert>
    <div v-else-if="data" class="flex flex-col gap-6">
      <UiCard class="min-w-0" data-testid="orchestrator-turns">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('activity.orchestrator.turns.title') }}</h2>
          <UiCardDescription>{{
            `${t('activity.orchestrator.turns.text')} ${t('usage.estimateNote')}`
          }}</UiCardDescription>
        </UiCardHeader>
        <UiCardContent>
          <StatisticsTable
            :caption="t('activity.orchestrator.turns.caption')"
            :name-header="t('activity.orchestrator.turns.kind')"
            :columns="turnColumns"
            :rows="turnRows"
          />
        </UiCardContent>
      </UiCard>

      <UiCard class="min-w-0" data-testid="orchestrator-decisions">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('activity.orchestrator.decisions.title') }}</h2>
          <UiCardDescription>{{ t('activity.orchestrator.decisions.text') }}</UiCardDescription>
        </UiCardHeader>
        <UiCardContent class="flex flex-col items-start gap-4">
          <StatisticsTable
            :caption="t('activity.orchestrator.decisions.caption')"
            :name-header="t('activity.orchestrator.decisions.action')"
            :columns="decisionColumns"
            :rows="decisionRows"
          />
          <NuxtLink :to="authorityLink" class="text-sm text-primary underline underline-offset-4">{{
            t('activity.orchestrator.decisions.change')
          }}</NuxtLink>
        </UiCardContent>
      </UiCard>

      <UiCard class="min-w-0" data-testid="orchestrator-answers">
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('activity.orchestrator.answers.title') }}</h2>
          <UiCardDescription>{{ t('activity.orchestrator.answers.text') }}</UiCardDescription>
        </UiCardHeader>
        <UiCardContent>
          <StatisticsTable
            :caption="t('activity.orchestrator.answers.caption')"
            :name-header="t('activity.orchestrator.answers.kind')"
            :columns="answerColumns"
            :rows="answerRows"
          />
        </UiCardContent>
      </UiCard>
    </div>
  </ViewFrame>
</template>
