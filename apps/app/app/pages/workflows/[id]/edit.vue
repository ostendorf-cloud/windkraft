<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft } from '@lucide/vue'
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

async function reload() {
  const result = await query.refetch()
  return result.data
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <UiButton as-child variant="ghost" size="sm">
        <NuxtLink :to="localePath(`/workflows/${id}`)">
          <ArrowLeft />
          {{ t('workflow.back') }}
        </NuxtLink>
      </UiButton>
    </div>
    <h1 tabindex="-1" class="min-w-0 text-xl font-semibold wrap-anywhere outline-none">
      {{ workflow ? t('workflow.editTitle', { name: workflow.name }) : t('nav.workflows') }}
    </h1>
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
    <p v-else-if="workflow?.built_in" class="max-w-prose text-sm text-muted-foreground">
      {{ t('workflow.builtInHint') }}
    </p>
    <WorkflowEditor v-else-if="workflow" :key="workflow.id" :workflow="workflow" :reload="reload" />
  </div>
</template>
