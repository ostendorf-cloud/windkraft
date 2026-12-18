<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus, Upload } from '@lucide/vue'

const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
useHead({ title: () => t('nav.workflows') })

const { query, items } = useWorkflowListQuery()
const status = useViewState(query, () => items.value.length)
const importing = ref(false)
</script>

<template>
  <ViewFrame
    :title="t('nav.workflows')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('workflows.empty.title')"
    :empty-text="t('workflows.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <UiButton variant="outline" @click="importing = true">
        <Upload />
        {{ t('workflow.import.button') }}
      </UiButton>
      <UiButton as-child>
        <NuxtLink :to="localePath('/workflows/new')">
          <Plus />
          {{ t('workflow.create.button') }}
        </NuxtLink>
      </UiButton>
    </template>
    <template #empty-action>
      <UiButton as-child>
        <NuxtLink :to="localePath('/workflows/new')">
          <Plus />
          {{ t('workflow.create.button') }}
        </NuxtLink>
      </UiButton>
    </template>
    <ul class="flex flex-col gap-2">
      <li v-for="workflow in items" :key="workflow.id">
        <UiItem as-child variant="outline" size="sm">
          <NuxtLink :to="localePath(`/workflows/${workflow.id}`)">
            <UiItemContent>
              <UiItemTitle>{{ workflow.name }}</UiItemTitle>
              <UiItemDescription>
                {{ t('workflows.stepCount', { count: workflow.steps.length }, workflow.steps.length) }}
                ·
                {{
                  [...new Set(workflow.steps.map((step) => label('workflows.stepType', step.type)))].join(
                    ', ',
                  )
                }}
              </UiItemDescription>
            </UiItemContent>
          </NuxtLink>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
    <template #dialogs>
      <WorkflowImportDialog v-model:open="importing" />
    </template>
  </ViewFrame>
</template>
