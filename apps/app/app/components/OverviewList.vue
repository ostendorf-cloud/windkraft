<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A list of the overview with its heading, its count and the states of `ViewState`.
defineProps<{
  title: string
  count: number | null
  status: ViewStatus
  error?: unknown
  emptyTitle: string
  emptyText?: string
}>()
const emit = defineEmits<{ retry: [] }>()
const id = useId()
</script>

<template>
  <section class="@container/rows min-w-0" :aria-labelledby="id" :aria-busy="status === 'loading'">
    <header class="mb-2 flex items-baseline justify-between gap-3 px-0.5">
      <h2 :id="id" class="text-sm font-semibold">
        {{ title
        }}<span v-if="count !== null" class="ml-2 font-normal text-muted-foreground tabular-nums">{{
          ' ' + count
        }}</span>
      </h2>
      <slot name="more" />
    </header>
    <ViewState
      :status="status"
      :error="error"
      :empty-title="emptyTitle"
      :empty-text="emptyText"
      @retry="emit('retry')"
    >
      <template v-if="$slots['empty-action']" #empty-action><slot name="empty-action" /></template>
      <ul class="divide-y overflow-hidden rounded-xl border bg-card">
        <slot />
      </ul>
    </ViewState>
  </section>
</template>
