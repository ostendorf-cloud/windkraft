<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One round, the parts in the order a person needs them: what the models disagree on, what all say, the
// recommendation and the decision, then the models with their state, opinion and cost. Every text of a model
// is untrusted and goes through MarkdownText or is shown as plain text.
const props = defineProps<{ round: Schemas['OpinionRound'] }>()

const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

function name(run: Schemas['RunChoice']): string {
  return modelName(run, t(`providers.name.${run.provider}`))
}
const names = computed(
  () => new Map(props.round.opinions.map((opinion) => [opinion.number, name(opinion.run)])),
)
const askedBy = computed(() => {
  const {
    requested_by: user,
    by_orchestrator: orchestrator,
    for_approval: approval,
    created_at: at,
  } = props.round
  const time = format.dateTime(at)
  if (orchestrator) return t('opinions.askedByOrchestrator', { time })
  if (approval) return t('opinions.startedByWindkraft', { time })
  return t('opinions.askedBy', { user: user?.github_login ?? t('app.name'), time })
})
function cost(value: number | null): string {
  return value === null ? t('opinions.costUnknown') : t('usage.approx', { cost: format.cost(value) })
}
</script>

<template>
  <div class="flex min-w-0 flex-col gap-4">
    <p class="text-sm wrap-anywhere text-muted-foreground" role="status">
      {{ t(`opinions.state.${round.state}`) }}
      <template v-if="round.state === 'running'"> · {{ t(`opinions.stage.${round.stage}`) }}</template>
      ·
      {{ askedBy }}
      · {{ t('opinions.total', { cost: cost(round.cost_usd) }) }}
    </p>
    <p class="text-sm text-muted-foreground">{{ t('usage.estimateNote') }}</p>
    <UiAlert v-if="round.failure_detail" variant="destructive" role="alert">
      <UiAlertDescription class="min-w-0 wrap-anywhere">{{ round.failure_detail }}</UiAlertDescription>
    </UiAlert>

    <div v-if="round.disputed.length" class="flex min-w-0 flex-col gap-2" data-testid="opinion-disputed">
      <p class="text-sm font-semibold">{{ t('opinions.disputed') }}</p>
      <ul class="flex flex-col gap-2">
        <li v-for="point in round.disputed" :key="point.id" class="min-w-0 rounded-md border p-3">
          <MarkdownText class="min-w-0 font-medium wrap-anywhere!" :source="point.statement" />
          <dl class="mt-2 flex flex-col gap-2 text-sm">
            <div v-for="position in point.positions" :key="position.number" class="min-w-0">
              <dt class="wrap-anywhere text-muted-foreground">{{ names.get(position.number) }}</dt>
              <dd class="flex min-w-0 flex-col gap-1">
                <MarkdownText class="wrap-anywhere!" :source="position.position" />
                <template v-if="position.reaction">
                  <div>
                    <UiBadge variant="outline">{{ t(`opinions.reaction.${position.reaction}`) }}</UiBadge>
                  </div>
                  <MarkdownText v-if="position.reason" class="wrap-anywhere!" :source="position.reason" />
                </template>
              </dd>
            </div>
          </dl>
        </li>
      </ul>
    </div>

    <div v-if="round.agreed.length" class="flex min-w-0 flex-col gap-1" data-testid="opinion-agreed">
      <p class="text-sm font-semibold">{{ t('opinions.agreed') }}</p>
      <ul class="list-disc pl-5 text-sm">
        <li v-for="(statement, index) in round.agreed" :key="index">
          <MarkdownText class="wrap-anywhere!" :source="statement" />
        </li>
      </ul>
    </div>

    <div v-if="round.recommendation" class="flex min-w-0 flex-col gap-1" data-testid="opinion-recommendation">
      <p class="text-sm font-semibold">{{ t('opinions.recommendation') }}</p>
      <MarkdownText class="wrap-anywhere!" :source="round.recommendation" />
    </div>
    <div v-if="round.decision" class="flex min-w-0 flex-col gap-1" data-testid="opinion-decision">
      <p class="text-sm font-semibold">{{ t('opinions.decision') }}</p>
      <MarkdownText class="wrap-anywhere!" :source="round.decision" />
    </div>

    <div class="flex min-w-0 flex-col gap-2" data-testid="opinion-models">
      <p class="text-sm font-semibold">{{ t('opinions.models') }}</p>
      <ul class="flex flex-col gap-2">
        <li v-for="opinion in round.opinions" :key="opinion.number" class="min-w-0 rounded-md border p-3">
          <div class="flex flex-wrap items-center gap-2 text-sm">
            <span class="min-w-0 font-medium wrap-anywhere">{{ name(opinion.run) }}</span>
            <UiBadge
              :variant="
                opinion.state === 'left_out' || opinion.state === 'failed' ? 'destructive' : 'secondary'
              "
            >
              {{ t(`opinions.run.${opinion.state}`) }}
            </UiBadge>
            <span class="text-muted-foreground">{{ cost(opinion.cost_usd) }}</span>
            <NuxtLink
              v-if="opinion.session_id"
              :to="localePath(`/sessions/${opinion.session_id}`)"
              class="text-primary underline underline-offset-4"
              >{{ t('opinions.session') }}</NuxtLink
            >
          </div>
          <p v-if="opinion.left_out" class="mt-1 text-sm">{{ t(`opinions.leftOut.${opinion.left_out}`) }}</p>
          <p v-if="opinion.detail" class="mt-1 text-sm wrap-anywhere text-muted-foreground">
            {{ opinion.detail }}
          </p>
          <div v-if="opinion.reaction_run" class="mt-1 flex min-w-0 flex-col gap-1 text-sm">
            <div class="flex flex-wrap items-center gap-2">
              <span>{{ t('opinions.reactionRun') }}</span>
              <UiBadge :variant="opinion.reaction_run.state === 'left_out' ? 'destructive' : 'secondary'">
                {{ t(`opinions.run.${opinion.reaction_run.state}`) }}
              </UiBadge>
            </div>
            <p v-if="opinion.reaction_run.left_out">
              {{ t(`opinions.leftOut.${opinion.reaction_run.left_out}`) }}
            </p>
            <p v-if="opinion.reaction_run.detail" class="wrap-anywhere text-muted-foreground">
              {{ opinion.reaction_run.detail }}
            </p>
          </div>
          <details v-if="opinion.text" class="mt-2 min-w-0">
            <summary class="cursor-pointer text-sm">{{ t('opinions.fullText') }}</summary>
            <MarkdownText class="mt-2 wrap-anywhere!" :source="opinion.text" />
          </details>
        </li>
        <li v-for="run in round.summary_runs" :key="run.kind" class="min-w-0 rounded-md border p-3">
          <div class="flex flex-wrap items-center gap-2 text-sm">
            <span class="font-medium">{{ t(`opinions.kind.${run.kind}`) }}</span>
            <UiBadge
              :variant="run.state === 'left_out' || run.state === 'failed' ? 'destructive' : 'secondary'"
            >
              {{ t(`opinions.run.${run.state}`) }}
            </UiBadge>
            <span class="text-muted-foreground">{{ cost(run.cost_usd) }}</span>
            <NuxtLink
              v-if="run.session_id"
              :to="localePath(`/sessions/${run.session_id}`)"
              class="text-primary underline underline-offset-4"
              >{{ t('opinions.session') }}</NuxtLink
            >
          </div>
          <p v-if="run.left_out" class="mt-1 text-sm">{{ t(`opinions.leftOut.${run.left_out}`) }}</p>
          <p v-if="run.detail" class="mt-1 text-sm wrap-anywhere text-muted-foreground">{{ run.detail }}</p>
        </li>
      </ul>
    </div>
  </div>
</template>
