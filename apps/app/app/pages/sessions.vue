<script setup lang="ts">
const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
const format = useFormat()
useHead({ title: () => t('nav.sessions') })

const scope = useQueryParam('scope')
const running = computed(() => scope.value === 'running')
const scopeModel = computed({
  get: () => (running.value ? 'running' : 'all'),
  set: (value: string) => {
    scope.value = value === 'running' ? 'running' : null
  },
})
const scopeOptions = computed(() => [
  { value: 'all', label: t('sessions.scope.all') },
  { value: 'running', label: t('sessions.scope.running') },
])

const { query, items } = useSessionListQuery(running)
const status = useViewState(query, () => items.value.length)

function runState(session: (typeof items.value)[number]): string {
  const run = session.runs.at(-1)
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
      <BaseSelect v-model="scopeModel" :label="t('sessions.scope.label')" :options="scopeOptions" />
    </template>
    <template #empty-action>
      <BaseLinkButton :to="localePath('/tasks')">{{ t('sessions.empty.action') }}</BaseLinkButton>
    </template>
    <ul class="flex flex-col gap-2">
      <li
        v-for="session in items"
        :key="session.id"
        class="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1 rounded-control border px-4 py-3"
      >
        <span class="w-14 shrink-0 text-sm text-muted-foreground tabular-nums"
          >#{{ session.task_number }}</span
        >
        <span class="min-w-0 flex-1 basis-48">
          <span class="block truncate font-medium">{{ session.task_title }}</span>
          <span class="block truncate text-sm text-muted-foreground">
            {{ session.step_name }} · {{ session.agent_profile }} · {{ session.model }}
          </span>
        </span>
        <span class="flex items-center gap-2">
          <span class="text-sm text-muted-foreground">{{ format.relative(session.updated_at) }}</span>
          <BaseBadge :tone="session.ended ? 'neutral' : 'accent'">{{ runState(session) }}</BaseBadge>
        </span>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
