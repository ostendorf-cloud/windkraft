<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, MessagesSquare } from '@lucide/vue'

// What several models say about the task: the newest round open, older rounds folded, and the button that
// starts the next one.
const props = defineProps<{ taskId: string; level: 'h2' | 'h3' }>()

const { t } = useI18n()
const format = useFormat()
const id = computed(() => props.taskId)
const { query, items } = useOpinionRoundsQuery(id)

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

    <UiAlert v-if="query.status.value === 'error'" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>
        <p>{{ t('opinions.loadFailed') }}</p>
        <UiButton variant="outline" size="sm" class="mt-2" @click="query.refetch()">{{
          t('states.error.retry')
        }}</UiButton>
      </UiAlertDescription>
    </UiAlert>
    <UiSkeleton v-else-if="query.isPending.value" class="h-10" />
    <p v-else-if="!latest" class="text-sm text-muted-foreground">{{ t('opinions.none') }}</p>
    <template v-else>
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

    <AskModelsDialog v-model:open="asking" :task-id="taskId" />
  </section>
</template>
