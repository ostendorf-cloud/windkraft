<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// How full each runner is. A row opens the details: its numbers, their history and what runs on it.
const { t } = useI18n()
const localePath = useLocalePath()
const details = useOverviewDetails()

const runners = useRunnerListQuery()
const status = useViewState(runners.query, () => runners.items.value.length)
const liveRuns = useLiveRuns()

const maxRows = 8
const rows = computed(() =>
  runners.items.value.slice(0, maxRows).map((runner) => {
    const { used, slots } = slotTotals(programRows(runner, liveRuns.of(runner.id)))
    return {
      runner,
      slots,
      percent: used === null || slots === 0 ? 0 : Math.min(100, (used / slots) * 100),
      text:
        slots === 0
          ? t('runners.noSlots')
          : t('runners.slots', { used: used ?? t('runners.metrics.unknown'), n: slots }, slots),
    }
  }),
)
const more = computed(() => runners.items.value.length - rows.value.length)
</script>

<template>
  <OverviewCard
    :title="t('overview.hosts.title')"
    :to="localePath('/runners')"
    :status="status"
    :error="runners.query.error.value"
    :empty-text="t('overview.hosts.empty.title')"
    data-testid="overview-runners"
    @retry="runners.query.refetch()"
  >
    <OverviewBlockers about="runners" class="mt-2" />
    <p v-if="status === 'empty'" class="mt-2 text-sm">
      <NuxtLink :to="localePath('/runners')" class="text-primary underline underline-offset-4">{{
        t('overview.hosts.empty.action')
      }}</NuxtLink>
    </p>
    <ul v-else class="mt-3 flex flex-col gap-3">
      <li v-for="row in rows" :key="row.runner.id">
        <NuxtLink
          :to="details.to('runners')"
          :data-item="`runner-${row.runner.id}`"
          class="block rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        >
          <span class="mb-1.5 flex items-baseline justify-between gap-2 text-sm">
            <span class="min-w-0 wrap-anywhere">{{ row.runner.name }}</span>
            <span class="shrink-0 text-muted-foreground tabular-nums">{{ row.text }}</span>
          </span>
          <UiProgress
            :model-value="row.percent"
            :aria-label="t('runners.slotsOf', { name: row.runner.name })"
            class="h-1.5 bg-muted *:rounded-full"
          />
          <span v-if="!row.runner.connected" class="mt-1 block text-[12.5px] text-destructive">{{
            t('runners.state.disconnected')
          }}</span>
        </NuxtLink>
      </li>
    </ul>
    <p v-if="more > 0" class="mt-3 text-sm">
      <NuxtLink :to="localePath('/runners')" class="text-muted-foreground underline underline-offset-4">{{
        t('overview.runners.more', { count: more }, more)
      }}</NuxtLink>
    </p>
  </OverviewCard>
</template>
