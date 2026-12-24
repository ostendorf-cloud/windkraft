<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { X } from '@lucide/vue'

const { t } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const localePath = useLocalePath()
useHead({ title: () => t('nav.sessions') })

// Every filter is in the URL: running, runner, project and task.
const scope = useQueryParam('scope')
const runner = useQueryParam('runner')
const project = useQueryParam('project')
const task = useQueryParam('task')
const scopeModel = computed({
  get: () => (scope.value === 'running' ? 'running' : 'all'),
  set: (value: string) => {
    scope.value = value === 'running' ? 'running' : null
  },
})
const runnerModel = computed({
  get: () => runner.value ?? '',
  set: (value: string) => {
    runner.value = value || null
  },
})
const projectModel = computed({
  get: () => project.value ?? '',
  set: (value: string) => {
    project.value = value || null
  },
})
const scopeOptions = computed(() => [
  { value: 'all', label: t('sessions.scope.all') },
  { value: 'running', label: t('sessions.scope.running') },
])

const runners = useRunnerListQuery()
const projects = useProjectListQuery(false)
const filters = computed<SessionFilters>(() => ({
  ...(scope.value === 'running' ? { running: true } : {}),
  ...(runner.value ? { runner_id: runner.value } : {}),
  ...(project.value ? { project_id: project.value } : {}),
  ...(task.value ? { task_id: task.value } : {}),
}))
const { query, items } = useSessionListQuery(filters)
const status = useViewState(query, () => items.value.length)

const runnerOptions = computed(() => {
  const options = [
    { value: '', label: t('filters.all') },
    ...runners.items.value.map((item) => ({ value: item.id, label: item.name })),
  ]
  // A deleted runner is in no list, but its sessions stay: the filter of the URL keeps its entry.
  const chosen = runner.value
  if (chosen && !options.some((option) => option.value === chosen)) {
    const name = items.value.find((session) => session.runner_id === chosen)?.runner_name
    options.push({ value: chosen, label: name ?? chosen })
  }
  return options
})

const projectOptions = computed(() => {
  const options = [
    { value: '', label: t('filters.all') },
    ...projects.items.value.map((item) => ({ value: item.id, label: item.name })),
  ]
  // An archived project is not in the list: the filter of the URL keeps its entry.
  const chosen = project.value
  if (chosen && !options.some((option) => option.value === chosen)) {
    const name = items.value.flatMap((session) => session.projects).find((item) => item.id === chosen)?.name
    options.push({ value: chosen, label: name ?? chosen })
  }
  return options
})

type Session = (typeof items.value)[number]
const lastRun = (session: Session) => session.runs.at(-1)
const isRunning = (session: Session) => ['starting', 'running'].includes(lastRun(session)?.state ?? '')

function runState(session: Session): string {
  const run = lastRun(session)
  if (!run) return t('sessions.noRun')
  const state = label('run.state', run.state)
  return run.failure ? `${state} · ${label('run.failure', run.failure)}` : state
}
</script>

<template>
  <ViewFrame
    :title="t('nav.sessions')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('sessions.empty.title')"
    :empty-text="t('sessions.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <FilterSelect v-model="scopeModel" :label="t('sessions.scope.label')" :options="scopeOptions" />
      <FilterSelect v-model="runnerModel" :label="t('sessions.runner')" :options="runnerOptions" />
      <FilterSelect v-model="projectModel" :label="t('filters.project')" :options="projectOptions" />
      <UiButton v-if="task" variant="outline" @click="task = null">
        {{ t('sessions.taskFilter') }}
        <X />
        <span class="sr-only">{{ t('sessions.clearTask') }}</span>
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton as-child variant="outline">
        <NuxtLink :to="localePath('/tasks')">{{ t('sessions.empty.action') }}</NuxtLink>
      </UiButton>
    </template>
    <ul class="flex flex-col gap-2">
      <li v-for="session in items" :key="session.id">
        <UiItem as-child variant="outline" size="sm">
          <NuxtLink :to="localePath(`/sessions/${session.id}`)">
            <UiItemMedia class="w-5">
              <RotorMark v-if="isRunning(session)" turning />
            </UiItemMedia>
            <UiItemContent class="min-w-0">
              <UiItemTitle class="w-full min-w-0 items-start">
                <span v-if="!sessionOwnerKey(session)" class="shrink-0 tabular-nums text-muted-foreground"
                  >#{{ session.task_number ?? session.initiative_number }}</span
                >
                <span class="min-w-0 wrap-anywhere">{{
                  sessionOwnerKey(session)
                    ? t(sessionOwnerKey(session)!)
                    : (session.task_title ?? session.step_name)
                }}</span>
              </UiItemTitle>
              <UiItemDescription class="line-clamp-none wrap-anywhere">
                <template v-if="session.projects.length">{{ sessionProjects(session) }} · </template>
                {{ session.step_name }} · {{ sessionAgent(session, thinkingLine(t, session.thinking)) }} ·
                {{ session.runner_name }}
              </UiItemDescription>
            </UiItemContent>
            <UiItemActions class="shrink-0">
              <span class="text-sm text-muted-foreground">{{ format.relative(session.updated_at) }}</span>
              <UiBadge :variant="session.ended ? 'outline' : 'secondary'">{{ runState(session) }}</UiBadge>
            </UiItemActions>
          </NuxtLink>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
