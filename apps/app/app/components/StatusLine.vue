<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The quiet row at the top of every page of a computer, at its right edge: what needs the person, only when
// something does, how many tasks are running, a dot while work is in progress, and per provider the logo, the
// limit that will not last or has the least left, and when it resets. The spending budget is never shown here.
// A phone does not show the row, `PhoneStatus` stands in its header. The row stays mounted there, so its
// refetch of the accounts serves both.
const { t } = useI18n()
const localePath = useLocalePath()

const waiting = useInboxCountQuery()
const scheduler = useSchedulerQuery()
const accounts = useProviderAccountsQuery()
const orchestrator = useOrchestratorQuery()
const silent = computed(() => orchestrator.data.value?.not_reacting ?? null)

// Reset times pass without an event: read again and count from a new "now" every minute.
const now = useNow()
watch(now, () => void accounts.refetch())

const left = computed(() =>
  statusLineLeft(agentCounts(waiting.data.value, scheduler.data.value), scheduler.data.value?.running_tasks),
)
const statuses = computed(() => providerStatuses(accounts.data.value?.items, now.value))
</script>

<template>
  <div
    class="sticky top-0 z-10 hidden flex-wrap items-center justify-end gap-x-4 gap-y-1 bg-background px-4 py-2 text-xs text-muted-foreground md:flex md:px-8"
    role="group"
    :aria-label="t('statusLine.label')"
    data-testid="status-line"
  >
    <div class="flex items-center gap-4">
      <NuxtLink
        v-if="left.needYou !== null"
        :to="localePath('/inbox')"
        class="inline-flex min-h-6 items-center whitespace-nowrap underline-offset-4 hover:underline"
      >
        {{ t('statusLine.needYou', { count: left.needYou ?? 0 }, left.needYou ?? 0) }}
      </NuxtLink>
      <NuxtLink
        v-if="silent"
        :to="localePath('/orchestrator')"
        class="inline-flex min-h-6 items-center font-medium text-destructive underline-offset-4 hover:underline"
        data-testid="status-orchestrator"
      >
        {{ silent.cause === 'daily_limit' ? t('statusLine.limitReached') : t('statusLine.notReacting') }}
      </NuxtLink>
      <NuxtLink
        v-if="left.running !== null"
        :to="localePath({ path: '/tasks', query: { state: runningTaskFilter } })"
        class="inline-flex min-h-6 items-center whitespace-nowrap tabular-nums text-muted-foreground underline-offset-4 hover:underline"
        :aria-label="t('statusLine.runningLabel', { count: left.running ?? 0 }, left.running ?? 0)"
        data-testid="status-running"
      >
        {{ t('statusLine.running', { count: left.running ?? 0 }, left.running ?? 0) }}
      </NuxtLink>
      <span
        v-if="left.working"
        class="inline-block size-2 animate-pulse rounded-full bg-primary motion-reduce:animate-none"
        role="img"
        :aria-label="t('statusLine.working')"
        data-testid="status-working"
      />
    </div>
    <ul class="flex flex-wrap items-center justify-end gap-x-4 gap-y-1">
      <li v-for="status in statuses" :key="status.provider">
        <ProviderStatusButton :status="status" :now="now" :data-testid="`status-${status.provider}`" />
      </li>
    </ul>
  </div>
</template>
