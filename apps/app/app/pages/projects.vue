<script setup lang="ts">
const { t } = useI18n()
const localePath = useLocalePath()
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
      <FilterSelect v-model="scopeModel" :label="t('projects.scope.label')" :options="scopeOptions" />
    </template>
    <ul class="flex flex-col gap-2">
      <li v-for="project in items" :key="project.id">
        <UiItem variant="outline" size="sm">
          <UiItemContent>
            <UiItemTitle>{{ project.name }}</UiItemTitle>
            <UiItemDescription>{{ project.repository_url }}</UiItemDescription>
          </UiItemContent>
          <UiItemActions>
            <span class="text-sm text-muted-foreground">
              {{ project.default_branch }} · {{ workflowNames.get(project.workflow_id) }}
            </span>
            <UiButton as-child variant="outline" size="sm">
              <NuxtLink :to="{ path: localePath('/board'), query: { project: project.id } }">
                {{ t('projects.openBoard') }}
              </NuxtLink>
            </UiButton>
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
