<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'

// The frame every view has: a title and the four states. Loading is a skeleton,
// empty names the next step, an error offers a retry, content is the slot. An
// error next to a list that is already there shows above the list.
const props = defineProps<{
  title: string
  status: ViewStatus
  error?: unknown
  emptyTitle: string
  emptyText: string
}>()

const emit = defineEmits<{ retry: [] }>()
const { t } = useI18n()

const errorText = computed(() =>
  props.error instanceof ApiError ? t(errorMessageKey(props.error.code)) : t('errors.network'),
)
</script>

<template>
  <section class="flex flex-col gap-6" :aria-busy="status === 'loading'">
    <header class="flex flex-wrap items-end justify-between gap-4">
      <h1 tabindex="-1" class="text-lg font-semibold outline-none">{{ title }}</h1>
      <div class="flex flex-wrap items-end gap-3">
        <slot name="filters" />
      </div>
    </header>

    <div v-if="status === 'loading'" role="status" class="flex flex-col gap-3">
      <span class="sr-only">{{ t('states.loading') }}</span>
      <BaseSkeleton v-for="n in 5" :key="n" class="h-14" />
    </div>

    <div
      v-else-if="status === 'error'"
      role="alert"
      class="flex flex-col items-start gap-3 rounded-control border border-destructive p-6"
    >
      <p class="flex items-center gap-2 font-medium text-destructive">
        <Icon name="lucide:circle-alert" aria-hidden="true" />
        {{ t('states.error.title') }}
      </p>
      <p class="text-sm">{{ errorText }}</p>
      <BaseButton @click="emit('retry')">
        <Icon name="lucide:refresh-cw" aria-hidden="true" />
        {{ t('states.error.retry') }}
      </BaseButton>
    </div>

    <div
      v-else-if="status === 'empty'"
      class="flex flex-col items-start gap-3 rounded-control border border-dashed p-6"
    >
      <p class="font-medium">{{ emptyTitle }}</p>
      <p class="text-sm text-muted-foreground">{{ emptyText }}</p>
      <slot name="empty-action" />
    </div>

    <template v-else>
      <div
        v-if="error"
        role="alert"
        class="flex flex-wrap items-center gap-3 rounded-control border border-destructive p-3"
      >
        <p class="flex flex-1 items-center gap-2 text-sm text-destructive">
          <Icon name="lucide:circle-alert" aria-hidden="true" />
          {{ errorText }}
        </p>
        <BaseButton @click="emit('retry')">{{ t('states.error.retry') }}</BaseButton>
      </div>
      <slot />
    </template>
  </section>
</template>
