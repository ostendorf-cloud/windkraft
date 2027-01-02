<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The row at the top of a page of a computer shows only warnings: an orchestrator that does not react, and a
// program whose accounts are all paused or used up. Without one there is no row. The counts stand in the menu
// and on the overview, every limit on the overview and on Accounts. A phone shows `PhoneStatus` in its header.
// The component stays mounted, so its refetch of the accounts serves both.
const { t } = useI18n()
const localePath = useLocalePath()

const accounts = useProviderAccountsQuery()
const orchestrator = useOrchestratorQuery()
const silent = computed(() => orchestrator.data.value?.not_reacting ?? null)

// Reset times pass without an event: read again and count from a new "now" every minute.
const now = useNow()
watch(now, () => void accounts.refetch())

const statuses = computed(() => providerStatuses(accounts.data.value?.items, now.value).filter(isStopped))
</script>

<template>
  <div
    v-if="silent || statuses.length > 0"
    class="sticky top-0 z-10 hidden flex-wrap items-center justify-end gap-x-4 gap-y-1 bg-background px-4 py-2 text-xs text-muted-foreground md:flex md:px-8"
    role="group"
    :aria-label="t('statusLine.label')"
    data-testid="status-line"
  >
    <NuxtLink
      v-if="silent"
      :to="localePath('/orchestrator')"
      class="inline-flex min-h-6 items-center font-medium text-destructive underline-offset-4 hover:underline"
      data-testid="status-orchestrator"
    >
      {{ silent.cause === 'daily_limit' ? t('statusLine.limitReached') : t('statusLine.notReacting') }}
    </NuxtLink>
    <ul v-if="statuses.length > 0" class="flex flex-wrap items-center justify-end gap-x-4 gap-y-1">
      <li v-for="status in statuses" :key="status.provider">
        <ProviderStatusButton :status="status" :now="now" :data-testid="`status-${status.provider}`" />
      </li>
    </ul>
  </div>
</template>
