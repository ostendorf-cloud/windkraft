<script setup lang="ts">
const { t } = useI18n()
const format = useFormat()
const label = useEnumLabel()
const localePath = useLocalePath()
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
    </template>
    <template #empty-action>
      <UiButton as-child variant="outline">
        <NuxtLink :to="localePath('/tasks')">{{ t('sessions.empty.action') }}</NuxtLink>
      </UiButton>
    </template>
    <ul class="flex flex-col gap-2">
      <li v-for="session in items" :key="session.id">
        <UiItem variant="outline" size="sm">
          <UiItemMedia class="w-5">
            <RotorMark v-if="isRunning(session)" turning />
          </UiItemMedia>
          <UiItemContent>
            <UiItemTitle>
              <span class="tabular-nums text-muted-foreground">#{{ session.task_number }}</span>
              <span class="truncate">{{ session.task_title }}</span>
            </UiItemTitle>
            <UiItemDescription>
              {{ session.step_name }} · {{ session.agent_profile }} · {{ session.model }}
            </UiItemDescription>
          </UiItemContent>
          <UiItemActions>
            <span class="text-sm text-muted-foreground">{{ format.relative(session.updated_at) }}</span>
            <UiBadge :variant="session.ended ? 'outline' : 'secondary'">{{ runState(session) }}</UiBadge>
          </UiItemActions>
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
