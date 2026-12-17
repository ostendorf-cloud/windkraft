<script setup lang="ts">
const { t } = useI18n()
useHead({ title: () => t('nav.projects') })

const scope = useQueryParam('scope')
const archived = computed(() => scope.value === 'archived')
const scopeModel = computed({
  get: () => (archived.value ? 'archived' : 'active'),
  set: (value: string) => {
    scope.value = value === 'archived' ? 'archived' : null
  },
})
const scopeOptions = computed(() => [
  { value: 'active', label: t('projects.scope.active') },
  { value: 'archived', label: t('projects.scope.archived') },
])

const { query, items } = useProjectListQuery(archived)
const workflows = useWorkflowListQuery()
const status = useViewState(query, () => items.value.length)
const workflowNames = computed(() => new Map(workflows.items.value.map((w) => [w.id, w.name])))
</script>

<template>
  <ViewFrame
    :title="t('nav.projects')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('projects.empty.title')"
    :empty-text="t('projects.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <BaseSelect v-model="scopeModel" :label="t('projects.scope.label')" :options="scopeOptions" />
    </template>
    <ul class="flex flex-col gap-2">
      <li
        v-for="project in items"
        :key="project.id"
        class="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1 rounded-control border px-4 py-3"
      >
        <span class="min-w-0 flex-1 basis-48">
          <span class="block truncate font-medium">{{ project.name }}</span>
          <span class="block truncate text-sm text-muted-foreground">{{ project.repository_url }}</span>
        </span>
        <span class="flex items-center gap-3 text-sm text-muted-foreground">
          <span>{{ project.default_branch }}</span>
          <span>{{ workflowNames.get(project.workflow_id) }}</span>
          <NuxtLinkLocale
            :to="{ path: '/board', query: { project: project.id } }"
            class="text-accent underline"
          >
            {{ t('projects.openBoard') }}
          </NuxtLinkLocale>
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
