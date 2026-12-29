<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
useHead({ title: () => t('nav.board') })

const projects = useProjectListQuery(false)
const chosen = useQueryParam('project')
const selected = useQueryParam('task')
const release = useQueryParam('release')
const route = useRoute()
const router = useRouter()

// Without a project in the URL the board shows the first project.
const projectId = computed(() => {
  const id = chosen.value
  if (!id) return projects.items.value[0]?.id ?? null
  return projects.items.value.some((project) => project.id === id) ? id : null
})
const projectModel = computed({
  get: () => projectId.value ?? '',
  // A release belongs to a project, so both change in one step.
  set: (value: string) =>
    void router.replace({ query: { ...route.query, project: value || undefined, release: undefined } }),
})
// A missing project may still turn up on a later page. Keep the board disabled
// until the replacement URL also drops the old project's release.
watchEffect(() => {
  const { query, items } = projects
  const first = items.value[0]
  if (
    chosen.value &&
    !projectId.value &&
    first &&
    query.status.value === 'success' &&
    query.asyncStatus.value === 'idle' &&
    !query.hasNextPage.value
  ) {
    projectModel.value = first.id
  }
})
const projectOptions = computed(() => projects.items.value.map((p) => ({ value: p.id, label: p.name })))

const current = computed(() => (release.value ? parseRelease(release.value) : null))
const q = useQueryParam('q')
const words = computed(() => searchWords(q.value))
const board = useBoardQuery(projectId, current, words)
const releases = useReleaseListQuery(projectId)
const releaseModel = computed({
  get: () => current.value ?? '',
  set: (value: string) => {
    release.value = value || null
  },
})
const releaseOptions = computed(() => {
  const versions = versionsOf(releases.items.value)
  const own = current.value
  if (own && own !== nextRelease && !versions.includes(own)) versions.push(own)
  return [
    { value: '', label: t('filters.all') },
    { value: nextRelease, label: t('releases.next') },
    ...versions.map((v) => ({ value: v, label: v })),
  ]
})
const projectStatus = useViewState(projects.query, () => projects.items.value.length)
// A board always has columns. With a search it is empty when no column has a match.
const boardStatus = useViewState(board, () => {
  const columns = board.data.value?.columns ?? []
  return words.value ? columns.reduce((sum, column) => sum + column.count, 0) : columns.length
})
const searching = computed(() => words.value !== undefined && projectStatus.value === 'content')
const hidden = computed(() => board.data.value?.hidden_matches ?? 0)
const hiddenText = computed(() => t('search.hidden.board', { count: hidden.value }, hidden.value))
const inTaskList = computed(() => localePath({ path: '/tasks', query: { q: words.value } }))
const emptyTitle = computed(() => t(searching.value ? 'search.empty.title' : 'board.empty.title'))
const emptyText = computed(() =>
  searching.value ? t('search.empty.text', { words: words.value }) : t('board.empty.text'),
)

const status = computed<ViewStatus>(() => {
  if (projectStatus.value !== 'content') return projectStatus.value
  if (!projectId.value) return projects.query.error.value ? 'error' : 'loading'
  return boardStatus.value === 'empty' ? 'empty' : boardStatus.value
})
const error = computed(() => projects.query.error.value ?? board.error.value)

function columnTitle(column: Schemas['BoardColumn']): string {
  if (column.kind === 'step') return column.name ?? column.key
  return label('task.state', column.key)
}

function retry() {
  void projects.query.refetch()
  if (projectId.value) void board.refetch()
}
</script>

<template>
  <SplitView :detail="selected !== null">
    <ViewFrame
      :title="t('nav.board')"
      :status="status"
      shape="board"
      :error="error"
      :empty-title="emptyTitle"
      :empty-text="emptyText"
      @retry="retry"
    >
      <template #filters>
        <TaskSearchField />
        <FilterSelect v-model="projectModel" :label="t('filters.project')" :options="projectOptions" />
        <FilterSelect v-model="releaseModel" :label="t('filters.release')" :options="releaseOptions" />
      </template>
      <template #empty-action>
        <HiddenMatches
          v-if="searching"
          :count="hidden"
          :text="hiddenText"
          :action="t('search.hidden.showList')"
          :to="inTaskList"
        />
        <UiButton v-else as-child variant="outline">
          <NuxtLink :to="localePath('/projects')">{{ t('board.empty.action') }}</NuxtLink>
        </UiButton>
      </template>
      <HiddenMatches
        :count="hidden"
        :text="hiddenText"
        :action="t('search.hidden.showList')"
        :to="inTaskList"
        class="justify-start"
      />
      <div v-if="board.data.value" class="flex flex-col gap-4 md:flex-row md:overflow-x-auto md:pb-2">
        <UiCard
          v-for="column in board.data.value.columns"
          :key="`${column.kind}:${column.key}`"
          role="region"
          :aria-label="columnTitle(column)"
          class="shrink-0 gap-3 py-4 md:w-80"
        >
          <UiCardHeader class="px-4">
            <h2 class="flex items-center justify-between text-sm leading-none font-semibold">
              <span class="truncate">{{ columnTitle(column) }}</span>
              <span class="text-muted-foreground tabular-nums">{{ column.count }}</span>
            </h2>
          </UiCardHeader>
          <UiCardContent class="px-4">
            <ul class="flex flex-col gap-2">
              <li v-for="task in column.tasks" :key="task.id">
                <TaskRow :task="task" :selected="selected === task.id" />
              </li>
            </ul>
          </UiCardContent>
        </UiCard>
      </div>
    </ViewFrame>
    <template #detail>
      <TaskDetail v-if="selected" :task-id="selected" variant="panel" />
    </template>
  </SplitView>
</template>
