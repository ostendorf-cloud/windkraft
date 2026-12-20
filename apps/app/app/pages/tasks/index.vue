<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { priorities, taskStates } from '@windkraft/api-client'

const { t } = useI18n()
useHead({ title: () => t('nav.tasks') })

const { state, priority, project, filters } = useTaskFilters()
const { query, items } = useTaskListQuery(filters)
const projects = useProjectListQuery(false)
const status = useViewState(query, () => items.value.length)
const selected = useQueryParam('task')

const projectNames = computed(() => new Map(projects.items.value.map((p) => [p.id, p.name])))

// A filter in the URL as a select. An empty value means no filter.
const all = computed(() => ({ value: '', label: t('filters.all') }))
const stateOptions = computed(() => [
  all.value,
  { value: openTaskFilter, label: t('filters.open') },
  ...taskStates.map((s) => ({ value: s, label: t(`task.state.${s}`) })),
])
const priorityOptions = computed(() => [
  all.value,
  ...priorities.map((p) => ({ value: p, label: t(`task.priority.${p}`) })),
])
const projectOptions = computed(() => [
  all.value,
  ...projects.items.value.map((p) => ({ value: p.id, label: p.name })),
])

function bind(param: Ref<string | null>) {
  return computed({
    get: () => param.value ?? '',
    set: (value: string) => {
      param.value = value || null
    },
  })
}
const stateModel = bind(state)
const priorityModel = bind(priority)
const projectModel = bind(project)
</script>

<template>
  <SplitView :detail="selected !== null">
    <ViewFrame
      :title="t('nav.tasks')"
      :status="status"
      :error="query.error.value"
      :empty-title="t('tasks.empty.title')"
      :empty-text="t('tasks.empty.text')"
      @retry="query.refetch()"
    >
      <template #filters>
        <FilterSelect v-model="stateModel" :label="t('filters.state')" :options="stateOptions" />
        <FilterSelect v-model="priorityModel" :label="t('filters.priority')" :options="priorityOptions" />
        <FilterSelect v-model="projectModel" :label="t('filters.project')" :options="projectOptions" />
        <NewTaskButton />
      </template>
      <template #empty-action>
        <NewTaskButton />
      </template>
      <ul class="flex flex-col gap-2">
        <li v-for="task in items" :key="task.id">
          <TaskRow
            :task="task"
            :selected="selected === task.id"
            :project-name="projectNames.get(task.project_id)"
          />
        </li>
      </ul>
      <LoadMore
        :visible="query.hasNextPage.value"
        :loading="query.isLoading.value"
        @more="query.loadNextPage()"
      />
    </ViewFrame>
    <template #detail>
      <TaskDetail v-if="selected" :task-id="selected" variant="panel" />
    </template>
  </SplitView>
</template>
