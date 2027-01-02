<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One open proposal of the orchestrator next to the list of the inbox. A proposal may have no task.
const props = defineProps<{ id: string }>()
const emit = defineEmits<{ decided: [] }>()

const { t } = useI18n()

const proposals = useOrchestratorLogQuery({ state: 'proposed' }, { all: true })
const entry = computed(() => proposals.items.value.find((item) => item.id === props.id))
const status = useViewState(proposals.query, () => (entry.value ? 1 : 0))

// The heading takes the focus when the proposal opens.
const heading = ref<{ $el: HTMLElement } | null>(null)
onMounted(() => heading.value?.$el.focus())
</script>

<template>
  <section class="flex flex-col gap-4" :aria-label="t('inbox.proposal.label')">
    <header class="min-h-9 pr-10">
      <UiSheetTitle ref="heading" tabindex="-1" class="text-lg font-semibold wrap-anywhere outline-none">
        {{ t('inbox.proposal.label') }}
      </UiSheetTitle>
    </header>
    <ViewState
      :status="status"
      :error="status === 'error' ? proposals.query.error.value : undefined"
      :empty-text="t('inbox.proposal.gone')"
      :count="1"
      @retry="proposals.query.refetch()"
    >
      <OrchestratorEntries :entries="entry ? [entry] : []" @decided="emit('decided')" />
    </ViewState>
  </section>
</template>
