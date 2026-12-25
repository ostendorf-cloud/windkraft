<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'
import { CircleAlert, RefreshCw } from '@lucide/vue'
import type { RouteLocationRaw } from 'vue-router'

// The frame every view has: back link (detail pages), title with the primary button beside it, intro,
// filters and the four states, in one of two widths, both left. Loading is a skeleton, empty names the next
// step, an error offers a retry, content is the slot. An error next to a list that is already there shows
// above the list.
const props = withDefaults(
  defineProps<{
    title: string
    status?: ViewStatus
    error?: unknown
    emptyTitle?: string
    emptyText?: string
    back?: { to: RouteLocationRaw; label: string }
    // `reading` is the narrow width of pages to read and of forms.
    width?: 'full' | 'reading'
  }>(),
  {
    status: 'content',
    error: undefined,
    emptyTitle: undefined,
    emptyText: undefined,
    back: undefined,
    width: 'full',
  },
)

const emit = defineEmits<{ retry: [] }>()
const { t } = useI18n()

const errorText = computed(() =>
  props.error instanceof ApiError ? t(errorMessageKey(props.error.code)) : t('errors.network'),
)
</script>

<template>
  <section
    class="flex flex-col gap-6"
    :class="{ 'max-w-3xl': width === 'reading' }"
    :aria-busy="status === 'loading'"
    data-testid="page-frame"
  >
    <header class="flex flex-col gap-3">
      <BackLink v-if="back" v-bind="back" />
      <div class="flex flex-wrap items-start gap-3">
        <!-- As high as a button, so the title stands at the same height with and without one. -->
        <div class="flex min-h-9 min-w-0 flex-1 basis-24 flex-wrap content-center items-center gap-2">
          <h1 tabindex="-1" class="min-w-0 text-xl font-semibold wrap-anywhere outline-none">
            <slot name="title">{{ title }}</slot>
          </h1>
          <slot name="badge" />
        </div>
        <slot name="action" />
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

    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-3">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton v-for="n in 5" :key="n" class="h-16" />
    </div>

    <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertTitle>{{ t('states.error.title') }}</UiAlertTitle>
      <UiAlertDescription>
        <p>{{ errorText }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="emit('retry')">
          <RefreshCw />
          {{ t('states.error.retry') }}
        </UiButton>
      </UiAlertDescription>
    </UiAlert>

    <UiEmpty v-else-if="status === 'empty'" class="border border-dashed">
      <UiEmptyHeader>
        <UiEmptyTitle class="wrap-anywhere">{{ emptyTitle }}</UiEmptyTitle>
        <UiEmptyDescription class="wrap-anywhere">{{ emptyText }}</UiEmptyDescription>
      </UiEmptyHeader>
      <UiEmptyContent v-if="$slots['empty-action']">
        <slot name="empty-action" />
      </UiEmptyContent>
    </UiEmpty>

    <template v-else>
      <UiAlert v-if="error" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription>
          <p>{{ errorText }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="emit('retry')">
            {{ t('states.error.retry') }}
          </UiButton>
        </UiAlertDescription>
      </UiAlert>
      <slot />
    </template>
    <!-- Dialogs of the view. They are always there: a button in the empty state opens one too. -->
    <slot name="dialogs" />
  </section>
</template>
