<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// What the orchestrator keeps from turn to turn: the notes of each turn and the change to the ones
// before. All of it is untrusted text.
const { t } = useI18n()
const format = useFormat()
const turns = useOrchestratorTurnsQuery()

const status = useViewState(turns.query, () => turns.items.value.length)
/** Each turn with the change of its notes to the next older turn that has notes. */
const rows = computed(() =>
  turns.items.value.map((turn, index) => {
    const before = turns.items.value.slice(index + 1).find((item) => item.notes)
    // The change of the oldest notes of a page shows only when the older page is read.
    const known = before !== undefined || !turns.query.hasNextPage.value
    return {
      turn,
      change: turn.notes && known ? notesChange(before?.notes ?? null, turn.notes) : null,
    }
  }),
)
</script>

<template>
  <div v-if="status === 'loading'" role="status" class="flex flex-col gap-3">
    <span class="sr-only">{{ t('states.loading') }}</span>
    <UiSkeleton v-for="n in 3" :key="n" class="h-24" />
  </div>
  <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
    <UiAlertDescription>
      <p>{{ t(describeFailure(turns.query.error.value).messageKey) }}</p>
      <UiButton variant="outline" size="sm" class="mt-3" @click="turns.query.refetch()">
        {{ t('states.error.retry') }}
      </UiButton>
    </UiAlertDescription>
  </UiAlert>
  <UiEmpty v-else-if="status === 'empty'" class="border border-dashed">
    <UiEmptyHeader>
      <UiEmptyTitle>{{ t('chat.notes.empty.title') }}</UiEmptyTitle>
      <UiEmptyDescription>{{ t('chat.notes.empty.text') }}</UiEmptyDescription>
    </UiEmptyHeader>
  </UiEmpty>
  <div v-else class="flex min-w-0 flex-col gap-3">
    <article
      v-for="{ turn, change } in rows"
      :key="turn.id"
      class="flex min-w-0 flex-col gap-2 rounded-lg border p-4 text-sm"
    >
      <div class="flex flex-wrap items-center gap-2">
        <h2 class="min-w-0 flex-1 basis-40 font-medium">{{ format.dateTime(turn.created_at) }}</h2>
        <UiBadge variant="secondary">{{ t(`chat.notes.stage.${turn.stage}`) }}</UiBadge>
        <UiBadge :variant="turn.state === 'failed' ? 'destructive' : 'secondary'">
          {{
            turn.source === 'external' && turn.state === 'dropped'
              ? t('chat.notes.interrupted')
              : t(`chat.notes.state.${turn.state}`)
          }}
        </UiBadge>
      </div>
      <p v-if="turn.cost_usd !== null" class="text-muted-foreground">{{ format.cost(turn.cost_usd) }}</p>
      <p v-if="turn.comment" class="whitespace-pre-wrap wrap-anywhere">{{ turn.comment }}</p>
      <p v-if="turn.failure_detail" class="text-destructive wrap-anywhere">{{ turn.failure_detail }}</p>
      <template v-if="turn.notes">
        <MarkdownText :source="turn.notes.text" class="min-w-0 wrap-anywhere" />
        <template v-if="turn.notes.open.length > 0">
          <h3 class="font-medium">{{ t('chat.notes.open') }}</h3>
          <ul class="list-disc pl-5">
            <li v-for="point in turn.notes.open" :key="point.id" class="wrap-anywhere">
              {{ point.text }}
              <UiBadge v-if="change?.added.includes(point.id)" variant="outline">
                {{ t('chat.notes.added') }}
              </UiBadge>
              <UiBadge v-else-if="change?.changed.includes(point.id)" variant="outline">
                {{ t('chat.notes.changed') }}
              </UiBadge>
            </li>
          </ul>
        </template>
        <template v-if="turn.notes.closed.length > 0">
          <h3 class="font-medium">{{ t('chat.notes.closed') }}</h3>
          <ul class="list-disc pl-5">
            <li v-for="point in turn.notes.closed" :key="point.id" class="wrap-anywhere">
              {{ point.id }}: {{ point.reason }}
            </li>
          </ul>
        </template>
        <details v-if="change && change.text.some((line) => line.kind !== 'same')">
          <summary class="cursor-pointer py-1">{{ t('chat.notes.diff') }}</summary>
          <div class="rounded-md border py-2 font-mono">
            <WorkflowDiffLines :lines="change.text" wrap />
          </div>
        </details>
      </template>
      <p v-else-if="turn.state === 'done' && turn.stage === 'sort'" class="text-muted-foreground">
        {{ t('chat.notes.sortHasNone') }}
      </p>
    </article>
    <LoadMore
      :visible="turns.query.hasNextPage.value"
      :loading="turns.query.isLoading.value"
      @more="turns.query.loadNextPage()"
    />
  </div>
</template>
