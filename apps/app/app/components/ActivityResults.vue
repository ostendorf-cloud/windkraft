<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { returnReasons, type Schemas } from '@windkraft/api-client'

// The view "Results" of Activity: how often work goes back, what fails, what the repeats cost and what
// becomes of the findings of agents. No split ranks persons.
const props = defineProps<{ results: Schemas['RunStatistics']; filtered: boolean }>()

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()
const format = useFormat()
const enumLabel = useEnumLabel()

// The split of the answer on the screen, which trails the switch while the next one loads.
const by = computed(() => props.results.group_by)
const groupLabel = computed(() => t(`activity.results.by.${by.value}`))

function groupName(group: Schemas['StatisticsGroup']): string {
  if (group.label) return group.label
  return by.value === 'model' ? t('activity.results.defaultModel') : t('activity.results.unknown')
}

interface Line {
  id: string
  name: string
  key?: string
  total: boolean
  numbers: Schemas['StatisticsNumbers']
}
const lines = computed<Line[]>(() => [
  ...props.results.groups.map((group) => ({
    id: group.key,
    name: groupName(group),
    key: group.key,
    total: false,
    numbers: group,
  })),
  { id: 'all', name: t('activity.results.total'), total: true, numbers: props.results.totals },
])

/** A number with the link to its tasks when there is at least one. */
function counted(value: number, selection: StatisticsSelection, note?: string): StatisticsCell {
  return {
    text: format.number(value),
    note,
    to:
      value > 0
        ? { path: localePath('/activity/tasks'), query: statisticsTasksQuery(route.query, selection) }
        : undefined,
  }
}
const plain = (text: string, note?: string): StatisticsCell => ({ text, note })

/** A share from 0 to 1, or the note that there are too few cases for one. */
const share = (value: number | null) =>
  value === null ? t('activity.results.fewCases') : format.percent(value * 100)

const table = (cells: (line: Line) => StatisticsCell[], from = lines.value) =>
  from.map((line) => ({ id: line.id, name: line.name, total: line.total, cells: cells(line) }))

const returnColumns = computed(() => [
  t('activity.results.allReturns'),
  ...returnReasons.map((reason) => enumLabel('activity.results.returnReason', reason)),
])
const returnRows = computed(() =>
  table(({ key, numbers }) => [
    counted(numbers.returns.total, { metric: 'returned', key }),
    ...returnReasons.map((reason) => counted(numbers.returns[reason], { metric: 'returned', key, reason })),
  ]),
)

// A task has no single step, so the split by step counts rounds in the total only.
const passColumns = computed(() => [
  t('activity.results.firstResults'),
  t('activity.results.sentBackFirst'),
  t('activity.results.firstPass'),
])
const passRows = computed(() =>
  table(({ key, numbers: { first_pass: pass } }) => [
    plain(format.number(pass.cases)),
    counted(pass.cases - pass.passed, { metric: 'not_first_pass', key }),
    plain(format.number(pass.passed), share(pass.share)),
  ]),
)
const roundColumns = computed(() => [
  t('activity.results.doneTasks'),
  t('activity.results.oneRound'),
  t('activity.results.median'),
  t('activity.results.slowestTenth'),
])
const roundRows = computed(() => {
  const value = (number: number | null) =>
    number === null ? t('activity.results.tooFew') : format.number(number)
  return lines.value.flatMap((line) => {
    const rounds = line.numbers.rounds
    if (!rounds) return []
    return table(
      () => [
        counted(rounds.tasks, { metric: 'rounds', key: line.key }),
        counted(
          rounds.first_pass,
          { metric: 'rounds', key: line.key, reason: 'first_pass' },
          share(rounds.first_pass_share),
        ),
        plain(value(rounds.median)),
        plain(value(rounds.slowest_tenth)),
      ],
      [line],
    )
  })
})

const failureRows = computed(() =>
  table(({ key, numbers }) => [
    plain(format.number(numbers.runs)),
    counted(numbers.failed_runs, { metric: 'failed', key }, share(numbers.failed_share)),
  ]),
)
const reasonRows = computed(() =>
  props.results.failures.by_reason.map((failure) => ({
    id: failure.reason,
    name: enumLabel('activity.results.failureReason', failure.reason),
    cells: [counted(failure.runs, { metric: 'failed', reason: failure.reason })],
  })),
)
const runnerRows = computed(() =>
  props.results.failures.by_runner.map((runner) => ({
    id: runner.runner_id,
    name: runner.name || t('activity.results.unknown'),
    cells: [plain(format.number(runner.runs))],
  })),
)
const checkRows = computed(() =>
  props.results.checks.map((check) => ({
    id: check.name,
    name: check.name,
    cells: [
      counted(check.failed, { metric: 'check_failed', check: check.name }),
      counted(check.passed_on_repeat, { metric: 'check_repeated', check: check.name }),
    ],
  })),
)

const costColumns = computed(() => [
  t('activity.results.repeatedRuns'),
  t('activity.results.afterFailure'),
  t('activity.results.anotherRound'),
  t('activity.results.runTime'),
  t('activity.results.usage'),
])
const costRows = computed(() =>
  table(({ key, numbers: { repeated } }) => [
    counted(repeated.total.runs, { metric: 'repeated', key }),
    counted(repeated.after_failure.runs, { metric: 'repeated', key, reason: 'after_failure' }),
    counted(repeated.another_round.runs, { metric: 'repeated', key, reason: 'another_round' }),
    plain(format.duration(repeated.total.run_seconds), share(repeated.total.run_seconds_share)),
    repeated.total.runs_with_usage === 0
      ? plain(t('activity.results.noUsage'))
      : plain(format.cost(repeated.total.cost_usd), share(repeated.total.cost_share)),
  ]),
)

const findings = computed(() => props.results.findings)
const findingRows = computed(() => {
  const found = findings.value
  if (!found) return []
  const row = (id: string, value: number, reason?: string, note?: string) => ({
    id,
    name: t(`activity.results.findings.${id}`),
    cells: [counted(value, { metric: 'finding', reason }, note)],
  })
  return [
    row('filed', found.filed),
    row('open', found.open, 'open'),
    row('done', found.done, 'done'),
    row('rejected', found.rejected.total, 'rejected', share(found.rejected_share)),
    row('duplicate', found.rejected.duplicate, 'duplicate'),
    row('notWanted', found.rejected.not_wanted, 'not_wanted'),
    row('notRecorded', found.rejected.not_recorded, 'not_recorded'),
  ]
})
</script>

<template>
  <div class="flex flex-col gap-6">
    <UiCard class="min-w-0" data-testid="results-returns">
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('activity.results.returns.title') }}</h2>
        <UiCardDescription>{{ t('activity.results.returns.text') }}</UiCardDescription>
      </UiCardHeader>
      <UiCardContent>
        <StatisticsTable
          :caption="t('activity.results.returns.caption')"
          :name-header="groupLabel"
          :columns="returnColumns"
          :rows="returnRows"
        />
      </UiCardContent>
    </UiCard>

    <UiCard class="min-w-0" data-testid="results-rounds">
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('activity.results.rounds.title') }}</h2>
        <UiCardDescription>{{ t('activity.results.rounds.text') }}</UiCardDescription>
      </UiCardHeader>
      <UiCardContent class="flex flex-col gap-6">
        <StatisticsTable
          :caption="t('activity.results.rounds.passCaption')"
          :name-header="groupLabel"
          :columns="passColumns"
          :rows="passRows"
        />
        <StatisticsTable
          :caption="t('activity.results.rounds.roundsCaption')"
          :name-header="groupLabel"
          :columns="roundColumns"
          :rows="roundRows"
        />
      </UiCardContent>
    </UiCard>

    <UiCard class="min-w-0" data-testid="results-failures">
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('activity.results.failures.title') }}</h2>
        <UiCardDescription>{{ t('activity.results.failures.text') }}</UiCardDescription>
      </UiCardHeader>
      <UiCardContent class="flex flex-col gap-6">
        <StatisticsTable
          :caption="t('activity.results.failures.caption')"
          :name-header="groupLabel"
          :columns="[t('activity.results.runs'), t('activity.results.failedRuns')]"
          :rows="failureRows"
        />
        <p v-if="reasonRows.length === 0" class="text-sm text-muted-foreground" role="status">
          {{ t('activity.results.failures.none') }}
        </p>
        <template v-else>
          <StatisticsTable
            :caption="t('activity.results.failures.reasonCaption')"
            :name-header="t('activity.results.reason')"
            :columns="[t('activity.results.failedRuns')]"
            :rows="reasonRows"
          />
          <StatisticsTable
            :caption="t('activity.results.failures.runnerCaption')"
            :name-header="t('activity.runnerLabel')"
            :columns="[t('activity.results.failedRuns')]"
            :rows="runnerRows"
          />
        </template>
        <p v-if="checkRows.length === 0" class="text-sm text-muted-foreground" role="status">
          {{ t('activity.results.checks.none') }}
        </p>
        <StatisticsTable
          v-else
          :caption="t('activity.results.checks.caption')"
          :name-header="t('activity.results.checks.name')"
          :columns="[t('activity.results.checks.failed'), t('activity.results.checks.passedOnRepeat')]"
          :rows="checkRows"
        />
      </UiCardContent>
    </UiCard>

    <UiCard class="min-w-0" data-testid="results-repeats">
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('activity.results.repeats.title') }}</h2>
        <UiCardDescription>{{ t('activity.results.repeats.text') }}</UiCardDescription>
      </UiCardHeader>
      <UiCardContent>
        <StatisticsTable
          :caption="t('activity.results.repeats.caption')"
          :name-header="groupLabel"
          :columns="costColumns"
          :rows="costRows"
        />
      </UiCardContent>
    </UiCard>

    <UiCard class="min-w-0" data-testid="results-findings">
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('activity.results.findings.title') }}</h2>
        <UiCardDescription>{{ t('activity.results.findings.text') }}</UiCardDescription>
      </UiCardHeader>
      <UiCardContent>
        <p v-if="filtered || !findings" class="text-sm text-muted-foreground" role="status">
          {{ t('activity.results.findings.unfiltered') }}
        </p>
        <StatisticsTable
          v-else
          :caption="t('activity.results.findings.caption')"
          :name-header="t('activity.results.findings.what')"
          :columns="[t('activity.results.tasks')]"
          :rows="findingRows"
        />
      </UiCardContent>
    </UiCard>
  </div>
</template>
