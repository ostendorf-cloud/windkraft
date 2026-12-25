<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The numbers at a glance: the agents and, per account, the tokens, the cost, the budget and a pause.
defineProps<{
  cards: ProviderCard[]
  counts: AgentCounts & { done: number }
  /** Runs that ended in the range, or `null` while the usage is not loaded. */
  runs: number | null
}>()

const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()
</script>

<template>
  <div class="flex flex-col gap-3" data-testid="overview-stats">
    <dl class="grid grid-cols-2 gap-3 lg:grid-cols-4">
      <div class="rounded-lg border p-3">
        <dt class="text-sm text-muted-foreground">{{ t('overview.stats.waiting') }}</dt>
        <dd class="text-2xl font-semibold tabular-nums" data-testid="stat-waiting">
          <NuxtLink :to="localePath('/inbox')" class="underline-offset-4 hover:underline">{{
            format.number(counts.waiting)
          }}</NuxtLink>
        </dd>
      </div>
      <div class="rounded-lg border p-3">
        <dt class="text-sm text-muted-foreground">{{ t('overview.stats.working') }}</dt>
        <dd class="text-2xl font-semibold tabular-nums" data-testid="stat-working">
          {{ format.number(counts.working) }}
        </dd>
      </div>
      <div class="rounded-lg border p-3">
        <dt class="text-sm text-muted-foreground">{{ t('overview.stats.done') }}</dt>
        <dd class="text-2xl font-semibold tabular-nums" data-testid="stat-done">
          {{ format.number(counts.done) }}
        </dd>
      </div>
      <div class="rounded-lg border p-3">
        <dt class="text-sm text-muted-foreground">{{ t('overview.stats.runs') }}</dt>
        <dd class="text-2xl font-semibold tabular-nums" data-testid="stat-runs">
          {{ runs === null ? '–' : format.number(runs) }}
        </dd>
        <dd class="text-xs text-muted-foreground">{{ t('overview.stats.runsHint') }}</dd>
      </div>
    </dl>

    <ul v-if="cards.length > 0" class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
      <li
        v-for="card in cards"
        :key="card.account"
        class="min-w-0 rounded-lg border p-3"
        data-testid="provider-tile"
      >
        <p class="font-medium wrap-anywhere">{{ accountTitle(card, t) }}</p>
        <p class="text-sm tabular-nums">
          {{ t('overview.stats.tokens', { tokens: format.number(card.tokenTotal) }) }}
          ·
          {{
            t('overview.stats.cost', {
              cost: card.partial
                ? t('usage.approxPartial', { cost: format.cost(card.costUsd) })
                : t('usage.approx', { cost: format.cost(card.costUsd) }),
            })
          }}
        </p>
        <p v-if="card.estimated" class="text-xs text-muted-foreground">{{ t('usage.estimated') }}</p>
        <p v-if="card.budgetToday !== null" class="text-sm text-muted-foreground tabular-nums">
          {{ t('overview.stats.budgetToday', { percent: format.percent(card.budgetToday) }) }}
        </p>
        <p v-if="card.budgetMonth !== null" class="text-sm text-muted-foreground tabular-nums">
          {{ t('overview.stats.budgetMonth', { percent: format.percent(card.budgetMonth) }) }}
        </p>
        <p v-if="card.pausedUntil" class="text-sm font-medium text-destructive">
          {{ t('overview.stats.paused', { time: format.dateTime(card.pausedUntil) }) }}
        </p>
      </li>
    </ul>
  </div>
</template>
