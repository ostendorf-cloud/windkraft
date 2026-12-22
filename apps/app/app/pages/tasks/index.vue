<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { priorities, taskStates } from '@windkraft/api-client'

const { t } = useI18n()
useHead({ title: () => t('nav.tasks') })

const { state, priority, project, release, filters } = useTaskFilters()
const route = useRoute()
const router = useRouter()
const { query, items } = useTaskListQuery(filters)
const projects = useProjectListQuery(false)
const status = useViewState(query, () => items.value.length)
const selected = useQueryParam('task')
const localePath = useLocalePath()

// While the list shows the running tasks, a line says how many more wait for a slot. It links
// to all waiting tasks, which include those a dependency holds: they take no slot.
const scheduler = useSchedulerQuery()
const waitingForSlot = computed(() =>
  state.value === runningTaskFilter ? (scheduler.data.value?.waiting ?? 0) : 0,
)

const projectNames = computed(() => new Map(projects.items.value.map((p) => [p.id, p.name])))

// A filter in the URL as a select. An empty value means no filter.
const all = computed(() => ({ value: '', label: t('filters.all') }))
const stateOptions = computed(() => [
  all.value,
  { value: openTaskFilter, label: t('filters.open') },
  { value: runningTaskFilter, label: t('filters.running') },
  { value: waitingTaskFilter, label: t('filters.waiting') },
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
// A release belongs to a project: another project starts without one, in one step.
const projectModel = computed({
  get: () => project.value ?? '',
  set: (value: string) =>
    void router.replace({ query: { ...route.query, project: value || undefined, release: undefined } }),
})
const releaseModel = bind(release)
const releases = useReleaseListQuery(project)
const versions = computed(() => versionsOf(releases.items.value))
const releaseOptions = computed(() => {
  const shown = release.value && !versions.value.includes(release.value) ? [release.value] : []
  return [
    all.value,
    { value: nextRelease, label: t('releases.next') },
    ...[...versions.value, ...shown.filter((v) => v !== nextRelease)].map((v) => ({ value: v, label: v })),
  ]
})

const selecting = ref(false)
const marked = ref<string[]>([])
watch([filters, selecting], () => (marked.value = []))
function mark(id: string, on: boolean) {
  marked.value = on
    ? [...marked.value, id].slice(0, maxReleaseTasks)
    : marked.value.filter((other) => other !== id)
}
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
        <FilterSelect
          v-if="project"
          v-model="releaseModel"
          :label="t('filters.release')"
          :options="releaseOptions"
        />
        <UiButton variant="outline" :aria-pressed="selecting" @click="selecting = !selecting">
          {{ t('releases.select') }}
        </UiButton>
        <NewTaskButton />
        <!-- A row of its own that adds no width to the filters, so they stay in place when the count changes.
             The negative margin takes back the gap of the filter row. -->
        <p v-if="waitingForSlot > 0" class="-ml-3 w-0 min-w-full text-sm">
          <NuxtLink
            :to="localePath({ path: '/tasks', query: { state: waitingTaskFilter } })"
            class="ml-3 inline-flex min-h-6 items-center text-muted-foreground underline underline-offset-4"
          >
            {{ t('tasks.waitingForSlot', { count: waitingForSlot }, waitingForSlot) }}
          </NuxtLink>
        </p>
      </template>
      <template #empty-action>
        <NewTaskButton />
      </template>
      <ReleaseBulkBar
        v-if="selecting"
        mode="set"
        :task-ids="marked"
        :versions="versions"
        class="mb-3"
        @done="marked = []"
      />
      <ul class="flex flex-col gap-2">
        <li v-for="task in items" :key="task.id">
          <SelectableTask
            :task="task"
            :selected="selected === task.id"
            :project-name="projectNames.get(task.project_id)"
            :selectable="selecting"
            :marked="marked.includes(task.id)"
            @mark="(on: boolean) => mark(task.id, on)"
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
