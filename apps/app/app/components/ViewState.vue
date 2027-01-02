<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The four states of everything that reads data: a skeleton in the shape of the content, an error with a retry,
// an empty state with the next step, or the content. An error beside content that is there shows above it.
withDefaults(
  defineProps<{
    status: ViewStatus
    error?: unknown
    errorTitle?: string
    /** Off when asking again cannot help, see `LoadError`. */
    canRetry?: boolean
    emptyTitle?: string
    emptyText?: string
    shape?: SkeletonShape
    count?: number
    /** `page` for the state of a whole view, `section` for a part of one: the distances differ, the form not. */
    size?: 'page' | 'section'
  }>(),
  {
    error: undefined,
    errorTitle: undefined,
    canRetry: true,
    emptyTitle: undefined,
    emptyText: undefined,
    shape: 'rows',
    count: undefined,
    size: 'section',
  },
)

const emit = defineEmits<{ retry: [] }>()
</script>

<template>
  <div
    class="flex min-w-0 flex-col"
    :class="size === 'page' ? 'gap-6' : 'gap-3'"
    :aria-busy="status === 'loading'"
  >
    <slot v-if="status === 'loading'" name="skeleton">
      <LoadingSkeleton
        :shape="shape"
        :count="count ?? (size === 'section' && shape === 'rows' ? 3 : undefined)"
      />
    </slot>

    <LoadError
      v-else-if="status === 'error'"
      :error="error"
      :title="errorTitle"
      :can-retry="canRetry"
      @retry="emit('retry')"
    />

    <UiEmpty
      v-else-if="status === 'empty'"
      class="border border-dashed"
      :class="{ 'p-4 md:p-6': size === 'section' }"
    >
      <UiEmptyHeader>
        <UiEmptyTitle v-if="emptyTitle" class="wrap-anywhere">{{ emptyTitle }}</UiEmptyTitle>
        <UiEmptyDescription v-if="emptyText" class="wrap-anywhere">{{ emptyText }}</UiEmptyDescription>
      </UiEmptyHeader>
      <UiEmptyContent v-if="$slots['empty-action']">
        <slot name="empty-action" />
      </UiEmptyContent>
    </UiEmpty>

    <template v-else>
      <LoadError v-if="error" :error="error" :title="errorTitle" @retry="emit('retry')" />
      <slot />
    </template>
  </div>
</template>
