<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
useHead({ title: () => t('overview.title') })

// The view lives in the URL: the selected item or the details of a number.
const { task, proposal, selected, selectNext } = useInboxSelection()
const details = useOverviewDetails()
const inbox = useInboxQuery()

const waiting = useInboxCountQuery()
const scheduler = useSchedulerQuery()
const counts = computed(() => {
  const running = scheduler.data.value?.running_tasks
  const needYou = waiting.data.value
  return [
    running === undefined ? null : t('overview.counts.running', { count: running }, running),
    needYou === undefined ? null : t('overview.counts.waiting', { count: needYou }, needYou),
  ]
    .filter((part) => part !== null)
    .join(', ')
})
</script>

<template>
  <SplitView
    :detail="selected !== null || details.part.value !== null"
    :close-label="selected ? t('task.detail.close') : t('overview.details.close')"
    :panel-keys="['range', 'compact']"
  >
    <ViewFrame :title="t('overview.title')">
      <template v-if="counts" #subtitle>
        <NuxtLink
          :to="details.to('totals')"
          data-item="totals"
          class="rounded-sm underline-offset-4 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
          data-testid="overview-counts"
          >{{ counts }}</NuxtLink
        >
      </template>
      <template #action><NewTaskButton plain /></template>

      <div class="grid items-start gap-7 @4xl/page-frame:grid-cols-[minmax(0,1fr)_21.25rem]">
        <div class="flex min-w-0 flex-col gap-6">
          <OverviewNeedsYou :selected="selected" />
          <OverviewRunning :selected="selected" />
        </div>
        <!-- The cards start beside the first row, below the heading of the list. -->
        <div class="flex min-w-0 flex-col gap-4 @4xl/page-frame:mt-7">
          <OverviewAccounts />
          <OverviewRunners />
          <OverviewFinished />
        </div>
      </div>
    </ViewFrame>
    <template #detail>
      <ProposalDetail
        v-if="proposal"
        :id="proposal"
        :key="proposal"
        @decided="selectNext(inbox.items.value)"
      />
      <TaskDetail
        v-else-if="task"
        :task-id="task"
        variant="panel"
        @responded="(audience) => selectNext(inbox.items.value, audience)"
      />
      <OverviewDetails v-else-if="details.part.value" :part="details.part.value" />
    </template>
  </SplitView>
</template>
