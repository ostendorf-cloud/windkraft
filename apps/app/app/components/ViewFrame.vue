<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'

// The frame every view has: back link (detail pages), title with one short line below it and the primary
// button beside it, intro, filters and the four states of `ViewState`, in a centered frame.
withDefaults(
  defineProps<{
    title: string
    status?: ViewStatus
    error?: unknown
    emptyTitle?: string
    emptyText?: string
    shape?: SkeletonShape
    count?: number
    back?: { to: RouteLocationRaw; label: string }
  }>(),
  {
    status: 'content',
    error: undefined,
    emptyTitle: undefined,
    emptyText: undefined,
    shape: 'rows',
    count: undefined,
    back: undefined,
  },
)

const emit = defineEmits<{ retry: [] }>()
</script>

<template>
  <section class="flex flex-col gap-6" :aria-busy="status === 'loading'" data-testid="page-frame">
    <header class="flex flex-col gap-3">
      <BackLink v-if="back" v-bind="back" />
      <div class="flex flex-wrap items-start gap-3">
        <div class="min-w-0 flex-1 basis-24">
          <!-- As high as a button, so the title stands at the same height with and without one. -->
          <div class="flex min-h-9 flex-wrap content-center items-center gap-2">
            <h1 tabindex="-1" class="min-w-0 text-xl font-semibold wrap-anywhere outline-none">
              <slot name="title">{{ title }}</slot>
            </h1>
            <slot name="badge" />
          </div>
          <div v-if="$slots.subtitle" class="text-sm text-muted-foreground"><slot name="subtitle" /></div>
        </div>
        <div v-if="$slots.action" class="flex max-w-full flex-wrap gap-2"><slot name="action" /></div>
      </div>
      <div v-if="$slots.intro" class="max-w-3xl text-sm text-muted-foreground empty:hidden">
        <slot name="intro" />
      </div>
      <div v-if="$slots.filters" class="flex flex-wrap items-end gap-3 empty:hidden">
        <slot name="filters" />
      </div>
    </header>

    <!-- What shows in every state below the header, such as a notice. -->
    <slot name="switch" />

    <ViewState
      size="page"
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
    <!-- Dialogs of the view. They are always there: a button in the empty state opens one too. -->
    <slot name="dialogs" />
  </section>
</template>
