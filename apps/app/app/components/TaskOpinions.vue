<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { MessagesSquare } from '@lucide/vue'

// What several models say about the task: the newest round open, older rounds folded, and the button that
// starts the next one.
const props = defineProps<{ taskId: string; level: 'h2' | 'h3' }>()

const { t } = useI18n()
const format = useFormat()
const id = computed(() => props.taskId)
const { query, items } = useOpinionRoundsQuery(id)

const status = useViewState(query, () => items.value.length)
const asking = ref(false)
const running = computed(() => items.value.some((round) => round.state === 'running'))
const latest = computed(() => items.value.at(0))
const older = computed(() => items.value.slice(1))
</script>

<template>
  <section class="flex min-w-0 flex-col gap-3" :aria-label="t('opinions.title')" data-testid="task-opinions">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <component :is="level" class="text-sm font-semibold">{{ t('opinions.title') }}</component>
      <UiButton
        variant="outline"
        size="sm"
        :disabled="running || query.isPending.value"
        @click="asking = true"
      >
        <MessagesSquare />
        {{ t('opinions.ask') }}
      </UiButton>
    </div>

    <ViewState
      :status="status"
      :error="query.error.value"
      :error-title="t('opinions.loadFailed')"
      :empty-text="t('opinions.none')"
      :count="1"
      @retry="query.refetch()"
    >
      <template v-if="latest">
        <OpinionRound :round="latest" />
        <details v-for="round in older" :key="round.id" class="min-w-0 rounded-md border p-3">
          <summary class="cursor-pointer text-sm">
            {{ t('opinions.older', { time: format.dateTime(round.created_at) }) }} ·
            {{ t(`opinions.state.${round.state}`) }}
          </summary>
          <OpinionRound class="mt-3" :round="round" />
        </details>
        <LoadMore
          :visible="query.hasNextPage.value"
          :loading="query.asyncStatus.value === 'loading'"
          @more="query.loadNextPage()"
        />
      </template>
    </ViewState>

    <AskModelsDialog v-model:open="asking" :task-id="taskId" />
  </section>
</template>
