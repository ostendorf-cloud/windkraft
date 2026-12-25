<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The decision records of the repositories of the projects. The filters live in the URL. With a project
// chosen, its concept and the state of its index show above the list.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const localePath = useLocalePath()
useHead({ title: () => t('nav.decisions') })

const project = useQueryParam('project')
const scopeParam = useQueryParam('scope')
const status = useQueryParam('status')
const words = useQueryParam('q')

const scope = computed(() => decisionScopes.find((value) => value === scopeParam.value))
const statuses = computed(() => statusesFromParam(status.value))
const q = computed(() => searchWords(words.value))
const filtered = computed(() => !!scope.value || statuses.value.length > 0 || !!q.value)

const filters = computed<DecisionFilters>(() => ({
  ...(project.value ? { project_id: project.value } : {}),
  ...(scope.value ? { scope: scope.value } : {}),
  ...(statuses.value.length > 0 ? { status: statuses.value } : {}),
  ...(q.value ? { q: q.value } : {}),
}))
const { query, items } = useDecisionListQuery(filters)
const concept = useConceptQuery(project)
const indexed = computed(() => !!concept.data.value?.indexed_at)

// An empty list of a project says why, so it waits for the state of the index.
const view = useViewState(query, () => items.value.length)
const state = computed<ViewStatus>(() =>
  view.value === 'empty' && project.value && !filtered.value && concept.status.value === 'pending'
    ? 'loading'
    : view.value,
)

const projects = useProjectListQuery(false)
// An archived project is not in the list: a link to it asks for the project itself.
const listed = computed(() => projects.items.value.find((p) => p.id === project.value))
const unlisted = useProjectQuery(() =>
  listed.value || projects.query.status.value === 'pending' ? null : project.value,
)
const projectOptions = computed(() => {
  const options = [
    { value: '', label: t('filters.all') },
    ...projects.items.value.map((p) => ({ value: p.id, label: p.name })),
  ]
  // The filter of the URL keeps its entry.
  if (project.value && !listed.value) {
    options.push({ value: project.value, label: unlisted.data.value?.name ?? project.value })
  }
  return options
})
const projectModel = computed({
  get: () => project.value ?? '',
  set: (value: string) => (project.value = value),
})
const scopeOptions = computed(() => [
  { value: '', label: t('filters.all') },
  ...decisionScopes.map((value) => ({ value, label: t(`decisions.scopeName.${value}`) })),
])
const scopeModel = computed({
  get: () => scope.value ?? '',
  set: (value: string) => (scopeParam.value = value),
})

function toggle(value: Schemas['DecisionStatus'], on: boolean) {
  status.value = statusParam(statuses.value, value, on)
}

function clearFilters() {
  void router.replace({ query: { ...route.query, scope: undefined, status: undefined, q: undefined } })
}

const emptyKind = computed(() => {
  if (filtered.value) return 'filtered'
  if (!project.value) return 'none'
  return indexed.value || concept.status.value === 'error' ? 'noRecords' : 'noIndex'
})

// The empty state of a project that was never read says it already.
const showConcept = computed(
  () => project.value !== null && !(state.value === 'empty' && emptyKind.value === 'noIndex'),
)

const linkTo = (id: string) => ({ path: localePath(`/decisions/${id}`), query: route.query })

function retry() {
  void query.refetch()
  if (project.value) void concept.refetch()
}
</script>

<template>
  <ViewFrame
    :title="t('nav.decisions')"
    :status="state"
    :error="query.error.value"
    :empty-title="t(`decisions.empty.${emptyKind}.title`)"
    :empty-text="t(`decisions.empty.${emptyKind}.text`)"
    @retry="retry"
  >
    <template #filters>
      <FilterSelect v-model="projectModel" :label="t('filters.project')" :options="projectOptions" />
      <FilterSelect v-model="scopeModel" :label="t('decisions.filter.scope')" :options="scopeOptions" />
      <fieldset class="flex min-w-0 flex-col gap-1.5">
        <legend class="mb-1.5 text-sm font-medium text-muted-foreground">
          {{ t('decisions.filter.status') }}
        </legend>
        <div class="flex min-h-9 flex-wrap items-center gap-x-4">
          <label
            v-for="value in decisionStatuses"
            :key="value"
            class="flex min-h-11 items-center gap-2 text-sm sm:min-h-6"
          >
            <UiCheckbox
              :model-value="statuses.includes(value)"
              @update:model-value="(on: unknown) => toggle(value, on === true)"
            />
            {{ t(`decisions.status.${value}`) }}
          </label>
        </div>
      </fieldset>
      <TaskSearchField
        :label="t('decisions.filter.search')"
        :placeholder="t('decisions.filter.searchPlaceholder')"
      />
    </template>

    <template #switch>
      <ProjectConceptCard v-if="showConcept" :query="concept" />
    </template>

    <template #empty-action>
      <UiButton v-if="emptyKind === 'filtered'" variant="outline" @click="clearFilters">
        {{ t('decisions.filter.clear') }}
      </UiButton>
      <UiButton v-else-if="emptyKind === 'noRecords'" variant="outline" @click="projectModel = ''">
        {{ t('decisions.empty.noRecords.action') }}
      </UiButton>
      <UiButton v-else as-child variant="outline">
        <NuxtLink
          v-if="emptyKind === 'noIndex'"
          :to="{ path: localePath('/tasks'), query: { project: project ?? undefined } }"
        >
          {{ t('decisions.empty.noIndex.action') }}
        </NuxtLink>
        <NuxtLink v-else :to="localePath('/projects')">{{ t('decisions.empty.none.action') }}</NuxtLink>
      </UiButton>
    </template>

    <ul class="flex flex-col gap-2">
      <li v-for="decision in items" :key="decision.id">
        <DecisionRow :decision="decision" :to="linkTo(decision.id)" />
      </li>
    </ul>
    <LoadMore
      :visible="!q && query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
