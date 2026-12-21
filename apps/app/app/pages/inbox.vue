<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
useHead({ title: () => t('nav.inbox') })

const { query, items, total } = useInboxQuery()
const status = useViewState(query, () => items.value.length)
const selected = useQueryParam('task')

function reason(item: (typeof items.value)[number]): string {
  if (item.task.escalation_reason) return item.task.escalation_reason
  const parts = [label('inbox.reason', item.reason)]
  if (item.human_kind) parts.push(label('human.kind', item.human_kind))
  return parts.join(' · ')
}

// After a response the next item is selected. The list is read again by then, so the order
// is taken before the answer goes out: the item after the selected one, else the one before.
function selectNext(audience?: string) {
  const ids = items.value.map((item) => item.task.id)
  selected.value = audience === 'operator' ? null : nextSelection(ids, selected.value)
}
</script>

<template>
  <SplitView :detail="selected !== null">
    <div class="flex flex-col gap-8">
      <ViewFrame
        :title="total > 0 ? t('inbox.titleWithCount', { count: total }) : t('nav.inbox')"
        :status="status"
        :error="query.error.value"
        :empty-title="t('inbox.empty.title')"
        :empty-text="t('inbox.empty.text')"
        @retry="query.refetch()"
      >
        <template #empty-action>
          <UiButton as-child variant="outline">
            <NuxtLink :to="localePath('/tasks')">{{ t('inbox.empty.action') }}</NuxtLink>
          </UiButton>
        </template>
        <ul class="flex flex-col gap-2">
          <li v-for="item in items" :key="item.task.id">
            <TaskRow
              :task="item.task"
              :selected="selected === item.task.id"
              :project-name="item.project_name"
              :note="reason(item)"
            />
          </li>
        </ul>
        <LoadMore
          :visible="query.hasNextPage.value"
          :loading="query.isLoading.value"
          @more="query.loadNextPage()"
        />
      </ViewFrame>
      <InboxOperator :selected="selected" />
      <InboxDone :selected="selected" />
    </div>
    <template #detail>
      <TaskDetail v-if="selected" :task-id="selected" variant="panel" @responded="selectNext" />
    </template>
  </SplitView>
</template>
