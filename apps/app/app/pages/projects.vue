<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const mutations = useAdminMutations()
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
const groups = usePriorityGroupsQuery()
const groupOptions = computed(() => [
  { value: '', label: t('priorityGroup.noGroup') },
  ...(groups.data.value ?? []).map((group) => ({ value: group.id, label: group.name })),
])
const status = useViewState(query, () => items.value.length)
const workflowNames = computed(() => new Map(workflows.items.value.map((w) => [w.id, w.name])))

// The dialogs. The edit dialog is keyed by the project, so that it starts from its values.
const creating = ref(false)
const editing = ref<Schemas['Project'] | null>(null)
const editOpen = computed({
  get: () => editing.value !== null,
  set: (value: boolean) => {
    if (!value) editing.value = null
  },
})
const archiving = ref<Schemas['Project'] | null>(null)
const archiveOpen = computed({
  get: () => archiving.value !== null,
  set: (value: boolean) => {
    if (!value) archiving.value = null
  },
})
const busy = ref(false)

const lifting = ref<Schemas['Project'] | null>(null)
const liftOpen = computed({
  get: () => lifting.value !== null,
  set: (value: boolean) => {
    if (!value) lifting.value = null
  },
})

async function lift(project: Schemas['Project']) {
  busy.value = true
  try {
    await mutations.liftMergeHold.mutateAsync(project.id)
    notify.success(t('project.branch.liftDone'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

// The select keeps what the person picked. After a failed save the value passes through that choice once,
// so that the select draws the saved group again.
const refused = ref<{ project: string; group: string } | null>(null)

async function setGroup(project: Schemas['Project'], group: string) {
  try {
    await mutations.setProjectPriorityGroup.mutateAsync({ id: project.id, group: group || null })
    notify.success(t('priorityGroup.changed'))
  } catch (error) {
    notify.failure(error)
    refused.value = { project: project.id, group }
    await nextTick()
    refused.value = null
  }
}

async function setArchived(project: Schemas['Project'], value: boolean) {
  busy.value = true
  try {
    await mutations.updateProject.mutateAsync({ id: project.id, changes: { archived: value } })
    notify.success(value ? t('project.archive.done') : t('project.restore.done'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <ViewFrame
    :title="t('nav.projects')"
    :status="status"
    :error="query.error.value"
    :empty-title="archived ? t('projects.emptyArchived.title') : t('projects.empty.title')"
    :empty-text="archived ? t('projects.emptyArchived.text') : t('projects.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <FilterSelect v-model="scopeModel" :label="t('projects.scope.label')" :options="scopeOptions" />
    </template>
    <template #action>
      <UiButton @click="creating = true">
        <Plus />
        {{ t('project.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton v-if="!archived" @click="creating = true">
        <Plus />
        {{ t('project.create.button') }}
      </UiButton>
    </template>
    <PriorityGroups v-if="!archived" />
    <ul class="flex flex-col gap-2">
      <li v-for="project in items" :key="project.id">
        <UiItem variant="outline" size="sm">
          <UiItemContent class="min-w-0">
            <UiItemTitle>{{ project.name }}</UiItemTitle>
            <UiItemDescription>{{ project.repository_url }}</UiItemDescription>
            <p class="text-sm text-muted-foreground">
              {{ project.default_branch }} · {{ workflowNames.get(project.workflow_id) }} ·
              {{
                project.runner_ids.length === 0
                  ? t('project.field.everyRunner')
                  : t('project.runnerCount', { count: project.runner_ids.length }, project.runner_ids.length)
              }}
            </p>
            <ProjectDefaultBranch
              v-if="project.default_branch_checks"
              :checks="project.default_branch_checks"
              :branch="project.default_branch"
              :busy="busy"
              @lift="lifting = project"
            />
          </UiItemContent>
          <FilterSelect
            v-if="!project.archived && groupOptions.length > 1"
            :model-value="refused?.project === project.id ? refused.group : (project.priority_group_id ?? '')"
            :label="t('priorityGroup.field')"
            :options="groupOptions"
            class="w-full min-w-0 sm:w-56"
            @update:model-value="setGroup(project, $event)"
          />
          <UiItemActions class="flex-wrap">
            <UiButton as-child variant="outline" size="sm">
              <NuxtLink :to="{ path: localePath('/decisions'), query: { project: project.id } }">
                {{ t('projects.openDecisions') }}
              </NuxtLink>
            </UiButton>
            <UiButton as-child variant="outline" size="sm">
              <NuxtLink :to="{ path: localePath('/board'), query: { project: project.id } }">
                {{ t('projects.openBoard') }}
              </NuxtLink>
            </UiButton>
            <template v-if="!project.archived">
              <UiButton variant="outline" size="sm" @click="editing = project">{{
                t('project.edit.button')
              }}</UiButton>
              <UiButton variant="outline" size="sm" @click="archiving = project">
                {{ t('project.archive.button') }}
              </UiButton>
            </template>
            <UiButton
              v-else
              variant="outline"
              size="sm"
              :disabled="busy"
              @click="setArchived(project, false)"
            >
              {{ t('project.restore.button') }}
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
    <template #dialogs>
      <ProjectDialog v-model:open="creating" />
      <ConfirmDialog
        v-model:open="liftOpen"
        :title="t('project.branch.liftTitle', { name: lifting?.name ?? '' })"
        :description="t('project.branch.liftText')"
        :confirm-label="t('project.branch.liftConfirm')"
        :cancel-label="t('dialog.cancel')"
        :busy="busy"
        @confirm="lifting && lift(lifting)"
      />
      <ProjectDialog v-if="editing" :key="editing.id" v-model:open="editOpen" :project="editing" />
      <ConfirmDialog
        v-model:open="archiveOpen"
        :title="t('project.archive.title', { name: archiving?.name ?? '' })"
        :description="t('project.archive.lost')"
        :confirm-label="t('project.archive.confirm')"
        :cancel-label="t('dialog.cancel')"
        :busy="busy"
        @confirm="archiving && setArchived(archiving, true)"
      />
    </template>
  </ViewFrame>
</template>
