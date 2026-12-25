<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Tokens and cost per run and per merged pull request, the tokens of one changed line, and what failed or
// repeated runs cost.
const props = defineProps<{
  averages: Schemas['UsageAverages'] | null
  failed: Schemas['UsageFailedRuns'] | null
  /** The merged pull requests of the range. */
  merged: number
  /** The changed lines of the merged tasks of the range. */
  changes: Changes | null
}>()

const { t } = useI18n()
const format = useFormat()

const value = (tokens: number, cost: number) =>
  t('usage.summary.line', { tokens: format.number(Math.round(tokens)), cost: format.cost(cost) })

const lineTokens = computed(() =>
  props.changes ? yieldPerLine(props.changes.tokens, changedLines(props.changes)) : null,
)
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-averages">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.averages.title') }}</h2>
      <UiCardDescription>{{ t('usage.averages.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <dl class="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        <div data-testid="usage-per-run">
          <dt class="text-sm text-muted-foreground">{{ t('usage.averages.perRun') }}</dt>
          <dd
            v-if="averages && averages.tokens_per_run !== null && averages.cost_usd_per_run !== null"
            class="text-lg font-semibold tabular-nums"
          >
            {{ value(averages.tokens_per_run, averages.cost_usd_per_run) }}
          </dd>
          <dd v-else class="text-sm">{{ t('usage.averages.noRun') }}</dd>
          <dd class="text-xs text-muted-foreground">{{ t('usage.averages.perRunText') }}</dd>
        </div>
        <div data-testid="usage-per-merge">
          <dt class="text-sm text-muted-foreground">{{ t('usage.averages.perMerge') }}</dt>
          <template
            v-if="
              averages &&
              averages.tokens_per_merged_pull_request !== null &&
              averages.cost_usd_per_merged_pull_request !== null
            "
          >
            <dd class="text-lg font-semibold tabular-nums">
              {{ value(averages.tokens_per_merged_pull_request, averages.cost_usd_per_merged_pull_request) }}
            </dd>
            <dd class="text-sm tabular-nums">
              {{ t('usage.averages.merged', { merged: format.number(merged) }) }}
            </dd>
          </template>
          <dd v-else class="text-sm">{{ t('usage.averages.noMerge') }}</dd>
          <dd class="text-xs text-muted-foreground">{{ t('usage.averages.perMergeText') }}</dd>
        </div>
        <div v-if="merged > 0 && changes" data-testid="usage-per-line">
          <dt class="text-sm text-muted-foreground">{{ t('usage.averages.perLine') }}</dt>
          <dd v-if="changes.tasks === 0" class="text-sm">{{ t('usage.averages.line.none') }}</dd>
          <template v-else>
            <dd v-if="lineTokens === null" class="text-sm">{{ t('usage.averages.line.noLines') }}</dd>
            <dd v-else class="text-lg font-semibold tabular-nums">
              {{ t('usage.averages.line.value', { tokens: format.number(lineTokens) }) }}
            </dd>
            <dd class="text-sm tabular-nums">
              {{
                t('usage.averages.line.counted', {
                  lines: format.number(changedLines(changes)),
                  tasks: format.number(changes.tasks),
                  merged: format.number(merged),
                })
              }}
            </dd>
            <dd class="text-xs text-muted-foreground">{{ t('usage.averages.line.text') }}</dd>
          </template>
        </div>
        <div data-testid="usage-failed">
          <dt class="text-sm text-muted-foreground">{{ t('usage.averages.failed') }}</dt>
          <template v-if="failed">
            <dd class="text-lg font-semibold tabular-nums">
              {{ format.cost(failed.cost_usd) }}
              <template v-if="failed.cost_share !== null"> · {{ format.ratio(failed.cost_share) }}</template>
            </dd>
            <dd class="text-sm tabular-nums">
              {{ t('usage.averages.runs', { runs: format.number(failed.runs) }) }}
            </dd>
          </template>
          <dd class="text-xs text-muted-foreground">{{ t('usage.averages.failedText') }}</dd>
        </div>
      </dl>
    </UiCardContent>
  </UiCard>
</template>
