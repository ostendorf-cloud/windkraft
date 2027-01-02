<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import TaskBoard from '~/components/TaskBoard.vue'
import TaskList from '~/components/TaskList.vue'

const { t } = useI18n()
useHead({ title: () => t('nav.tasks') })

// The list and the board are two views of the same tasks. The filters, the search and the open task are in
// the URL, so they stay when the view changes.
const view = useQueryParam('view')
const selected = useQueryParam('task')
const views = computed(() => [
  { value: 'list', label: t('tasks.view.list') },
  { value: 'board', label: t('tasks.view.board') },
])
</script>

<template>
  <SplitView :detail="selected !== null" :close-label="t('task.detail.close')">
    <component :is="view === 'board' ? TaskBoard : TaskList" :selected="selected">
      <template #tabs>
        <ViewTabs :label="t('tasks.view.label')" param="view" :views="views" />
      </template>
    </component>
    <template #detail>
      <TaskDetail v-if="selected" :task-id="selected" variant="panel" />
    </template>
  </SplitView>
</template>
