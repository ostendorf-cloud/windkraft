<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
defineProps<{ selected: string | null }>()
const { t } = useI18n()
const label = useEnumLabel()
const { query, items, total } = useInboxQuery('operator')

function reason(item: (typeof items.value)[number]): string {
  if (item.human_kind) return label('human.kind', item.human_kind)
  if (item.task.attention_reason) return label('task.attention', item.task.attention_reason)
  return label('inbox.reason', item.reason)
}
</script>

<template>
  <details v-if="total || query.error.value">
    <summary class="cursor-pointer">
      <h2 class="inline text-lg font-semibold">{{ t('inbox.operator', { count: total }) }}</h2>
    </summary>
    <UiButton v-if="query.error.value" variant="outline" @click="query.refetch()">
      {{ t('states.error.retry') }}
    </UiButton>
    <ul class="mt-3 flex flex-col gap-2">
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
  </details>
</template>
