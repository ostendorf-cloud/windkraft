<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { X } from '@lucide/vue'

// One open proposal of the orchestrator next to the list of the inbox. A proposal may have no task.
const props = defineProps<{ id: string }>()
const emit = defineEmits<{ decided: [] }>()

const { t } = useI18n()
const route = useRoute()

const proposals = useOrchestratorLogQuery({ state: 'proposed' }, { all: true })
const entry = computed(() => proposals.items.value.find((item) => item.id === props.id))
const status = useViewState(proposals.query, () => (entry.value ? 1 : 0))
const closeTo = computed(() => ({ path: route.path, query: { ...route.query, proposal: undefined } }))

// The heading takes the focus when the proposal opens.
const heading = ref<HTMLElement | null>(null)
onMounted(() => heading.value?.focus())
</script>

<template>
  <section class="flex flex-col gap-4" :aria-label="t('inbox.proposal.label')">
    <header class="flex items-start justify-between gap-3">
      <h2 ref="heading" tabindex="-1" class="min-w-0 text-xl font-semibold wrap-anywhere outline-none">
        {{ t('inbox.proposal.label') }}
      </h2>
      <UiButton as-child variant="ghost" size="icon-sm" :aria-label="t('inbox.proposal.close')">
        <NuxtLink :to="closeTo"><X /></NuxtLink>
      </UiButton>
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
