<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
useHead({ title: () => t('nav.board') })

const projects = useProjectListQuery(false)
const chosen = useQueryParam('project')
const selected = useQueryParam('task')

// Without a project in the URL the board shows the first project.
const projectId = computed(() => chosen.value ?? projects.items.value[0]?.id ?? null)
const projectModel = computed({
  get: () => projectId.value ?? '',
  set: (value: string) => {
    chosen.value = value || null
  },
})
const projectOptions = computed(() => projects.items.value.map((p) => ({ value: p.id, label: p.name })))

const board = useBoardQuery(projectId)
const projectStatus = useViewState(projects.query, () => projects.items.value.length)
const boardStatus = useViewState(board, () => board.data.value?.columns.length ?? 0)

const status = computed<ViewStatus>(() => {
  if (projectStatus.value !== 'content') return projectStatus.value
  return boardStatus.value === 'empty' ? 'empty' : boardStatus.value
})
const error = computed(() => projects.query.error.value ?? board.error.value)

function columnTitle(column: Schemas['BoardColumn']): string {
  if (column.kind === 'step') return column.name ?? column.key
  return label('task.state', column.key)
}

function retry() {
  void projects.query.refetch()
  void board.refetch()
}
</script>

<template>
  <SplitView :detail="selected !== null">
    <ViewFrame
      :title="t('nav.board')"
      :status="status"
      :error="error"
      :empty-title="t('board.empty.title')"
      :empty-text="t('board.empty.text')"
      @retry="retry"
    >
      <template #filters>
        <BaseSelect v-model="projectModel" :label="t('filters.project')" :options="projectOptions" />
      </template>
      <template #empty-action>
        <BaseLinkButton :to="localePath('/projects')">{{ t('board.empty.action') }}</BaseLinkButton>
      </template>
      <div v-if="board.data.value" class="flex flex-col gap-4 md:flex-row md:overflow-x-auto md:pb-2">
        <section
          v-for="column in board.data.value.columns"
          :key="`${column.kind}:${column.key}`"
          class="flex shrink-0 flex-col gap-2 rounded-control bg-muted p-3 md:w-64"
          :aria-label="columnTitle(column)"
        >
          <h2 class="flex items-center justify-between text-sm font-semibold">
            <span class="truncate">{{ columnTitle(column) }}</span>
            <span class="text-muted-foreground tabular-nums">{{ column.count }}</span>
          </h2>
          <ul class="flex flex-col gap-2">
            <li v-for="task in column.tasks" :key="task.id">
              <TaskRow :task="task" :selected="selected === task.id" />
            </li>
          </ul>
        </section>
      </div>
    </ViewFrame>
    <template #detail>
      <TaskDetail v-if="selected" :task-id="selected" />
    </template>
  </SplitView>
</template>
