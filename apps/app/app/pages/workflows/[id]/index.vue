<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft, CircleAlert, CopyPlus, GitCompare, Pencil, Trash2 } from '@lucide/vue'
import { ApiError } from '@windkraft/api-client'

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const id = computed(() => String(route.params.id))
const query = useWorkflowQuery(id)
const workflow = computed(() => query.data.value ?? null)
const status = useViewState(query, () => (workflow.value ? 1 : 0))
useHead({ title: () => workflow.value?.name ?? t('nav.workflows') })

const errorText = computed(() =>
  query.error.value instanceof ApiError ? t(errorMessageKey(query.error.value.code)) : t('errors.network'),
)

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
  if (!workflow.value) return
  deleting.value = true
  refused.value = null
  try {
    await mutations.deleteWorkflow.mutateAsync(workflow.value.id)
    deleteOpen.value = false
    notify.success(t('workflow.delete.done'))
    await navigateTo(localePath('/workflows'))
  } catch (error) {
    if (error instanceof ApiError && error.code === 'conflict') refused.value = error.message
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
  <div class="flex flex-col gap-6">
    <div>
      <UiButton as-child variant="ghost" size="sm">
        <NuxtLink :to="localePath('/workflows')">
          <ArrowLeft />
          {{ t('nav.workflows') }}
        </NuxtLink>
      </UiButton>
    </div>
    <div class="flex min-w-0 flex-wrap items-center gap-2">
      <h1 tabindex="-1" class="min-w-0 text-xl font-semibold wrap-anywhere outline-none">
        {{ workflow?.name ?? t('nav.workflows') }}
      </h1>
      <UiBadge v-if="workflow?.built_in" variant="secondary">
        {{ t('workflows.builtIn', { release: workflow.release }) }}
      </UiBadge>
    </div>
    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-3">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton class="h-10 w-1/2" />
      <UiSkeleton class="h-40" />
    </div>
    <UiAlert v-else-if="status === 'error' || status === 'empty'" variant="destructive" role="alert">
      <UiAlertTitle>{{ t('states.error.title') }}</UiAlertTitle>
      <UiAlertDescription>
        <p>{{ errorText }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="query.refetch()">{{
          t('states.error.retry')
        }}</UiButton>
      </UiAlertDescription>
    </UiAlert>
    <template v-else-if="workflow">
      <div class="flex max-w-prose flex-col gap-1 text-sm text-muted-foreground">
        <p data-testid="workflow-revision">
          {{ t('workflow.revision', { revision: workflow.revision }) }}
        </p>
        <p v-if="workflow.origin" class="wrap-anywhere" data-testid="workflow-origin">
          {{ t('workflow.origin', { name: workflow.origin.name, revision: workflow.origin.revision }) }}
        </p>
        <p>{{ workflow.built_in ? t('workflow.builtInHint') : t('workflow.ownHint') }}</p>
      </div>
      <div class="flex flex-wrap gap-2">
        <UiButton v-if="!workflow.built_in" as-child>
          <NuxtLink :to="localePath(`/workflows/${workflow.id}/edit`)">
            <Pencil />
            {{ t('workflow.edit') }}
          </NuxtLink>
        </UiButton>
        <UiButton
          type="button"
          :variant="workflow.built_in ? 'default' : 'outline'"
          :disabled="copying"
          @click="customize"
        >
          <CopyPlus />
          {{ t('workflow.customize.button') }}
        </UiButton>
        <UiButton v-if="!workflow.built_in && workflow.origin" as-child variant="outline">
          <NuxtLink :to="localePath(`/workflows/${workflow.id}/compare`)">
            <GitCompare />
            {{ t('workflow.compare.button') }}
          </NuxtLink>
        </UiButton>
        <UiButton v-if="!workflow.built_in" type="button" variant="outline" @click="deleteOpen = true">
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
            <UiButton variant="destructive" :disabled="deleting" @click="remove">
              {{ t('workflow.delete.button') }}
            </UiButton>
          </UiAlertDialogFooter>
        </UiAlertDialogContent>
      </UiAlertDialog>
    </template>
  </div>
</template>
