<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
defineProps<{ selected: string | null }>()
const { t } = useI18n()
const { query, items, total } = useInboxQuery('orchestrator')
const orchestrator = useOrchestratorQuery()

// While the orchestrator is off, everything needs a person. What is still here stays in sight.
const shown = computed(() => {
  const mode = orchestrator.data.value?.mode
  return total.value > 0 || !!query.error.value || (mode !== undefined && mode !== 'off')
})
</script>

<template>
  <details v-if="shown">
    <summary class="cursor-pointer">
      <h2 class="inline text-lg font-semibold">{{ t('inbox.orchestrator.title', { count: total }) }}</h2>
    </summary>
    <UiButton v-if="query.error.value" variant="outline" @click="query.refetch()">
      {{ t('states.error.retry') }}
    </UiButton>
    <p v-else-if="items.length === 0" class="mt-3 text-sm text-muted-foreground">
      {{ t('inbox.orchestrator.empty') }}
    </p>
    <ul class="mt-3 flex flex-col gap-2">
      <li v-for="item in items" :key="item.id">
        <InboxRow :item="item" :selected="selected" />
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </details>
</template>
