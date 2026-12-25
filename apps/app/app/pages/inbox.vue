<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const localePath = useLocalePath()
definePageMeta({ ownOrchestratorNotice: true })
useHead({ title: () => t('nav.inbox') })

const { query, items, total } = useInboxQuery()
const status = useViewState(query, () => items.value.length)
const { task, proposal, selected, selectNext } = useInboxSelection()
</script>

<template>
  <SplitView :detail="selected !== null">
    <div class="flex flex-col gap-6">
      <ViewFrame
        :title="
          total > 0 ? t('overview.needsYou.titleWithCount', { count: total }) : t('overview.needsYou.title')
        "
        :status="status"
        :error="query.error.value"
        :empty-title="t('inbox.empty.title')"
        :empty-text="t('inbox.empty.text')"
        @retry="query.refetch()"
      >
        <template #switch>
          <OrchestratorNotice link />
        </template>
        <template #empty-action>
          <UiButton as-child variant="outline">
            <NuxtLink :to="localePath('/tasks')">{{ t('inbox.empty.action') }}</NuxtLink>
          </UiButton>
        </template>
        <ul class="flex flex-col gap-2">
          <li v-for="item in items" :key="item.id">
            <InboxRow :item="item" :selected="selected" />
          </li>
        </ul>
        <LoadMore
          :visible="query.hasNextPage.value"
          :loading="query.isLoading.value"
          @more="query.loadNextPage()"
        />
      </ViewFrame>
      <InboxOrchestrator :selected="selected" />
      <InboxDone :selected="task" />
    </div>
    <template #detail>
      <!-- A phone shows the detail in place of the list and of its notice. -->
      <OrchestratorNotice link class="mb-4 md:hidden" />
      <ProposalDetail v-if="proposal" :id="proposal" :key="proposal" @decided="selectNext(items)" />
      <TaskDetail
        v-else-if="task"
        :task-id="task"
        variant="panel"
        @responded="(audience) => selectNext(items, audience)"
      />
    </template>
  </SplitView>
</template>
