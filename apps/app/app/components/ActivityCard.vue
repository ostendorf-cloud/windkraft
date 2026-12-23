<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One card of the Activity page: a title, what it counts and which filters it follows, then its content.
// A failed query shows its own error with a retry, so the other cards stay.
defineProps<{
  title: string
  text: string
  follows?: string
  /** No answer yet. */
  pending: boolean
  /** The query failed and there is no answer to keep on the screen. */
  failed: boolean
}>()

const emit = defineEmits<{ retry: [] }>()
const { t } = useI18n()
</script>

<template>
  <UiCard class="min-w-0">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ title }}</h2>
      <UiCardDescription>
        <p>{{ text }}</p>
        <p v-if="follows">{{ follows }}</p>
      </UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-3">
      <UiAlert v-if="failed" variant="destructive" role="alert">
        <UiAlertDescription>
          <p>{{ t('states.error.title') }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="emit('retry')">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <UiSkeleton v-else-if="pending" class="h-48" />
      <slot v-else />
    </UiCardContent>
  </UiCard>
</template>
