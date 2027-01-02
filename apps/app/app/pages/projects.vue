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

// The dialogs that a button or the menu of a row starts.
const remember = useOpener(() => creating.value || editOpen.value || archiveOpen.value || liftOpen.value)
/** The button that has the focus, for a start that does not say which button it was. */
const focused = () => remember(document.activeElement as HTMLElement)
function create() {
  focused()
  creating.value = true
}
function askLift(project: Schemas['Project']) {
  focused()
  lifting.value = project
}
function askEdit(project: Schemas['Project'], button: HTMLElement) {
  remember(button)
  editing.value = project
}
function askArchive(project: Schemas['Project'], button: HTMLElement) {
  remember(button)
  archiving.value = project
}

const boardPath = (project: Schemas['Project']) => ({
  path: localePath('/tasks'),
  query: { view: 'board', project: project.id },
})
const decisionsPath = (project: Schemas['Project']) => ({
  path: localePath('/decisions'),
  query: { project: project.id },
})

async function lift(project: Schemas['Project']) {
  if (busy.value) return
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
  if (busy.value) return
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
      <UiButton @click="create">
        <Plus />
        {{ t('project.create.button') }}
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton v-if="!archived" @click="create">
        <Plus />
        {{ t('project.create.button') }}
      </UiButton>
    </template>
    <PriorityGroups v-if="!archived" />
    <ul class="flex flex-col gap-2">
      <li v-for="project in items" :key="project.id" class="min-w-0">
        <ListRow
          :title="project.name"
          :line="[
            project.repository_url,
            project.default_branch,
            workflowNames.get(project.workflow_id),
            project.runner_ids.length === 0
              ? t('project.field.everyRunner')
              : t('project.runnerCount', { count: project.runner_ids.length }, project.runner_ids.length),
          ]"
        >
          <template v-if="project.default_branch_checks" #details>
            <ProjectDefaultBranch
              :checks="project.default_branch_checks"
              :branch="project.default_branch"
              :busy="busy"
              @lift="askLift(project)"
            />
          </template>
          <template v-if="!project.archived && groupOptions.length > 1" #control>
            <FilterSelect
              :model-value="
                refused?.project === project.id ? refused.group : (project.priority_group_id ?? '')
              "
              :label="t('priorityGroup.field')"
              :options="groupOptions"
              class="w-full min-w-0 sm:w-56"
              @update:model-value="setGroup(project, $event)"
            />
          </template>
          <template #action>
            <UiButton v-if="!project.archived" as-child variant="outline" size="sm">
              <NuxtLink :to="boardPath(project)">{{ t('projects.openBoard') }}</NuxtLink>
            </UiButton>
            <PendingButton
              v-else
              variant="outline"
              size="sm"
              :pending="busy"
              @click="setArchived(project, false)"
            >
              {{ t('project.restore.button') }}
            </PendingButton>
          </template>
          <template #menu>
            <RowMenu v-slot="{ choose }" :name="project.name">
              <template v-if="!project.archived">
                <UiDropdownMenuItem @select="choose((button) => askEdit(project, button))">
                  {{ t('project.edit.button') }}
                </UiDropdownMenuItem>
                <UiDropdownMenuItem @select="choose((button) => askArchive(project, button))">
                  {{ t('project.archive.button') }}
                </UiDropdownMenuItem>
              </template>
              <UiDropdownMenuItem v-else as-child>
                <NuxtLink :to="boardPath(project)">{{ t('projects.openBoard') }}</NuxtLink>
              </UiDropdownMenuItem>
              <UiDropdownMenuItem as-child>
                <NuxtLink :to="decisionsPath(project)">{{ t('projects.openDecisions') }}</NuxtLink>
              </UiDropdownMenuItem>
            </RowMenu>
          </template>
        </ListRow>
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
