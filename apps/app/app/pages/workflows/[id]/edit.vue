<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const id = computed(() => String(route.params.id))
const query = useWorkflowQuery(id)
const workflow = computed(() => query.data.value ?? null)
const status = useViewState(query, () => (workflow.value ? 1 : 0))
useHead({ title: () => workflow.value?.name ?? t('nav.workflows') })

async function reload() {
  const result = await query.refetch()
  return result.data
}
</script>

<template>
  <ViewFrame
    :title="workflow ? t('workflow.editTitle', { name: workflow.name }) : t('nav.workflows')"
    :status="status === 'empty' ? 'error' : status"
    shape="detail"
    :error="query.error.value"
    :back="{ to: localePath(`/workflows/${id}`), label: t('workflow.back') }"
    @retry="query.refetch()"
  >
    <p v-if="workflow?.built_in" class="max-w-prose text-sm text-muted-foreground">
      {{ t('workflow.builtInHint') }}
    </p>
    <WorkflowEditor v-else-if="workflow" :key="workflow.id" :workflow="workflow" :reload="reload" />
  </ViewFrame>
</template>
