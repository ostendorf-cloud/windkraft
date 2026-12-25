<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One section of the overview with its heading and the states of `ViewState`: a failed section does not take
// the others down.
withDefaults(
  defineProps<{
    title: string
    status: ViewStatus
    error?: unknown
    emptyTitle: string
    emptyText: string
    shape?: SkeletonShape
    count?: number
  }>(),
  { error: undefined, shape: 'rows', count: undefined },
)

const emit = defineEmits<{ retry: [] }>()
const id = useId()
</script>

<template>
  <section class="flex min-w-0 flex-col gap-3" :aria-labelledby="id" :aria-busy="status === 'loading'">
    <header class="flex flex-wrap items-end justify-between gap-3">
      <h2 :id="id" class="text-lg font-semibold">{{ title }}</h2>
      <slot name="actions" />
    </header>

    <ViewState
      :status="status"
      :error="error"
      :empty-title="emptyTitle"
      :empty-text="emptyText"
      :shape="shape"
      :count="count"
      @retry="emit('retry')"
    >
      <template v-if="$slots.skeleton" #skeleton><slot name="skeleton" /></template>
      <template v-if="$slots['empty-action']" #empty-action><slot name="empty-action" /></template>
      <slot />
    </ViewState>
  </section>
</template>
