<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft, Download } from '@lucide/vue'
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
async function exportYaml() {
  if (!workflow.value) return
  try {
    const textBody = await mutations.exportWorkflow(workflow.value.id)
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([textBody], { type: 'application/yaml' }))
    link.href = url
    link.download = `${
      workflow.value.name
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '') || 'workflow'
    }.yaml`
    link.click()
    // The download has started. The address of the file is not needed any more.
    setTimeout(() => URL.revokeObjectURL(url), 0)
  } catch (error) {
    notify.failure(error)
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
      <p v-if="workflow.built_in" class="max-w-prose text-sm text-muted-foreground">
        {{ t('workflow.builtInHint') }}
      </p>
      <p v-else class="max-w-prose text-sm text-muted-foreground">{{ t('workflow.ownHint') }}</p>
      <div>
        <UiButton type="button" variant="outline" @click="exportYaml">
          <Download />
          {{ t('workflow.export') }}
        </UiButton>
      </div>
      <WorkflowFlow
        :rules="workflow.rules"
        :steps="workflow.steps"
        :default-run="settings.data.value?.default_run ?? null"
        @change-run="runStep = $event"
      />
      <StepRunDialog
        v-if="runStep"
        :key="runStep"
        v-model:open="runOpen"
        :workflow="workflow"
        :step-key="runStep"
      />
    </template>
  </div>
</template>
