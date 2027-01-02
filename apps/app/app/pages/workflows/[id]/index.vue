<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CopyPlus, GitCompare, Pencil, Trash2 } from '@lucide/vue'
import { ApiError } from '@windkraft/api-client'

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const id = computed(() => String(route.params.id))
const query = useWorkflowQuery(id)
const workflow = computed(() => query.data.value ?? null)
const status = useViewState(query, () => (workflow.value ? 1 : 0))
useHead({ title: () => workflow.value?.name ?? t('nav.workflows') })

// The flow or the YAML. The choice is in the address, so a reload and a shared link show the same.
const view = useQueryParam('view')
const yamlView = computed(() => view.value === 'yaml')

const settings = useSettingsQuery()
const runStep = ref<string | null>(null)
const runOpen = computed({
  get: () => runStep.value !== null,
  set: (value: boolean) => {
    if (!value) runStep.value = null
  },
})

const notify = useNotify()
const mutations = useAdminMutations()
const copying = ref(false)
/** Copies the workflow and opens the editor of the copy. */
async function customize() {
  if (copying.value) return
  if (!workflow.value) return
  copying.value = true
  try {
    const copy = await mutations.copyWorkflow.mutateAsync(workflow.value.id)
    notify.success(t('workflow.customize.done', { name: copy.name }))
    await navigateTo(localePath(`/workflows/${copy.id}/edit`))
  } catch (error) {
    notify.failure(error)
  } finally {
    copying.value = false
  }
}

const deleteOpen = ref(false)
/** Why the server refused the delete. It names what still uses the workflow. */
const refused = ref<string | null>(null)
const deleting = ref(false)
watch(deleteOpen, () => (refused.value = null))
async function remove() {
  if (deleting.value) return
  if (!workflow.value) return
  deleting.value = true
  refused.value = null
  try {
    await mutations.deleteWorkflow.mutateAsync(workflow.value.id)
    deleteOpen.value = false
    notify.success(t('workflow.delete.done'))
    await navigateTo(localePath('/workflows'))
  } catch (error) {
    if (error instanceof ApiError && error.code === 'conflict') refused.value = failureText(error, t)
    else {
      deleteOpen.value = false
      notify.failure(error)
    }
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <ViewFrame
    :title="workflow?.name ?? t('nav.workflows')"
    :status="status === 'empty' ? 'error' : status"
    shape="detail"
    :error="query.error.value"
    :back="{ to: localePath('/workflows'), label: t('nav.workflows') }"
    @retry="query.refetch()"
  >
    <template v-if="workflow?.built_in" #badge>
      <UiBadge variant="secondary">
        {{ t('workflows.builtIn', { release: workflow.release }) }}
      </UiBadge>
    </template>
    <template v-if="status === 'content' && workflow" #action>
      <PendingButton v-if="workflow.built_in" type="button" :pending="copying" @click="customize">
        <CopyPlus />
        {{ t('workflow.customize.button') }}
      </PendingButton>
      <UiButton v-else as-child>
        <NuxtLink :to="localePath(`/workflows/${workflow.id}/edit`)">
          <Pencil />
          {{ t('workflow.edit') }}
        </NuxtLink>
      </UiButton>
    </template>
    <template v-if="status === 'content' && workflow" #intro>
      <div class="flex flex-col gap-1">
        <p data-testid="workflow-revision">
          {{ t('workflow.revision', { revision: workflow.revision }) }}
        </p>
        <p v-if="workflow.origin" class="wrap-anywhere" data-testid="workflow-origin">
          {{ t('workflow.origin', { name: workflow.origin.name, revision: workflow.origin.revision }) }}
        </p>
        <p>{{ workflow.built_in ? t('workflow.builtInHint') : t('workflow.ownHint') }}</p>
      </div>
    </template>

    <template v-if="workflow">
      <div v-if="!workflow.built_in" class="flex flex-wrap gap-2">
        <PendingButton type="button" variant="outline" :pending="copying" @click="customize">
          <CopyPlus />
          {{ t('workflow.customize.button') }}
        </PendingButton>
        <UiButton v-if="workflow.origin" as-child variant="outline">
          <NuxtLink :to="localePath(`/workflows/${workflow.id}/compare`)">
            <GitCompare />
            {{ t('workflow.compare.button') }}
          </NuxtLink>
        </UiButton>
        <UiButton type="button" variant="outline" @click="deleteOpen = true">
          <Trash2 />
          {{ t('workflow.delete.button') }}
        </UiButton>
      </div>
      <div class="flex flex-wrap gap-2" role="group" :aria-label="t('workflow.view.label')">
        <UiButton
          type="button"
          size="sm"
          :variant="yamlView ? 'ghost' : 'secondary'"
          :aria-pressed="!yamlView"
          @click="view = null"
        >
          {{ t('workflow.flow.title') }}
        </UiButton>
        <UiButton
          type="button"
          size="sm"
          :variant="yamlView ? 'secondary' : 'ghost'"
          :aria-pressed="yamlView"
          @click="view = 'yaml'"
        >
          {{ t('workflow.yaml.title') }}
        </UiButton>
      </div>
      <WorkflowYaml v-if="yamlView" :id="workflow.id" :name="workflow.name" />
      <WorkflowFlow
        v-else
        :rules="workflow.rules"
        :steps="workflow.steps"
        :default-run="settings.data.value?.default_run ?? null"
        editable
        title-hidden
        @change-run="runStep = $event"
      />
    </template>

    <template v-if="workflow" #dialogs>
      <StepRunDialog
        v-if="runStep"
        :key="runStep"
        v-model:open="runOpen"
        :workflow="workflow"
        :step-key="runStep"
      />
      <UiAlertDialog v-model:open="deleteOpen">
        <UiAlertDialogContent>
          <UiAlertDialogHeader>
            <UiAlertDialogTitle class="wrap-anywhere">
              {{ t('workflow.delete.title', { name: workflow.name }) }}
            </UiAlertDialogTitle>
            <UiAlertDialogDescription>{{ t('workflow.delete.description') }}</UiAlertDialogDescription>
          </UiAlertDialogHeader>
          <UiAlert v-if="refused" variant="destructive" role="alert">
            <CircleAlert />
            <UiAlertDescription class="wrap-anywhere">{{ refused }}</UiAlertDescription>
          </UiAlert>
          <UiAlertDialogFooter>
            <UiAlertDialogCancel>{{ t('dialog.cancel') }}</UiAlertDialogCancel>
            <PendingButton variant="destructive" :pending="deleting" @click="remove">
              {{ t('workflow.delete.button') }}
            </PendingButton>
          </UiAlertDialogFooter>
        </UiAlertDialogContent>
      </UiAlertDialog>
    </template>
  </ViewFrame>
</template>
