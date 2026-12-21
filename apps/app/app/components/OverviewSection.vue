<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'
import { CircleAlert, RefreshCw } from '@lucide/vue'

// One section of the overview with its own states: a failed section does not take the others down.
const props = defineProps<{
  title: string
  status: ViewStatus
  error?: unknown
  emptyTitle: string
  emptyText: string
}>()

const emit = defineEmits<{ retry: [] }>()
const { t } = useI18n()
const id = useId()

const errorText = computed(() =>
  props.error instanceof ApiError ? t(errorMessageKey(props.error.code)) : t('errors.network'),
)
</script>

<template>
  <section class="flex min-w-0 flex-col gap-3" :aria-labelledby="id" :aria-busy="status === 'loading'">
    <header class="flex flex-wrap items-end justify-between gap-3">
      <h2 :id="id" class="text-lg font-semibold">{{ title }}</h2>
      <slot name="actions" />
    </header>

    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-2">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <UiSkeleton v-for="n in 3" :key="n" class="h-14" />
    </div>

    <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertTitle>{{ t('overview.section.failed') }}</UiAlertTitle>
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
        <UiEmptyTitle>{{ emptyTitle }}</UiEmptyTitle>
        <UiEmptyDescription>{{ emptyText }}</UiEmptyDescription>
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
  </section>
</template>
