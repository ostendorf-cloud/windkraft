<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The line at the top of every page: what waits for the person, what works, what is done, and each
// account that is paused or has a budget. It reads the same queries as the overview.
const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

const waiting = useInboxCountQuery()
const done = useInboxDoneQuery()
const scheduler = useSchedulerQuery()
const budgets = useBudgetsQuery()

const counts = computed(() => agentCounts(waiting.data.value, scheduler.data.value, done.total.value))
const items = computed(() => statusItems(budgets.data.value, scheduler.data.value))
</script>

<template>
  <div
    class="sticky top-0 z-10 flex flex-wrap items-center gap-x-4 gap-y-1 border-b bg-background px-4 py-2 text-sm md:px-8"
    role="group"
    :aria-label="t('statusLine.label')"
    data-testid="status-line"
  >
    <NuxtLink :to="localePath('/inbox')" class="font-medium underline-offset-4 hover:underline">
      {{ t('statusLine.needYou', { count: counts.waiting }, counts.waiting) }}
    </NuxtLink>
    <span>{{ t('statusLine.working', { count: counts.working }) }}</span>
    <span>{{ t('statusLine.done', { count: counts.done }) }}</span>
    <template v-for="item in items" :key="item.key">
      <span v-if="item.kind === 'paused'" class="text-destructive">
        {{ t('statusLine.paused', { provider: item.provider, time: format.dateTime(item.until) }) }}
      </span>
      <span v-else class="text-muted-foreground tabular-nums">
        {{ t('statusLine.budget', { provider: item.provider, percent: format.percent(item.percent ?? 0) }) }}
      </span>
    </template>
  </div>
</template>
