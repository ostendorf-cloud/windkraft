<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, RefreshCw } from '@lucide/vue'

// The one alert for a read that failed: the title says what failed, the sentence why, and a button asks again.
const props = withDefaults(
  defineProps<{
    error?: unknown
    title?: string
    /** Replaces the sentence that the error gives. */
    text?: string
    /** Off when asking again cannot help, such as for an item that does not exist. */
    canRetry?: boolean
  }>(),
  { error: undefined, title: undefined, text: undefined, canRetry: true },
)

const emit = defineEmits<{ retry: [] }>()
const { t } = useI18n()

const sentence = computed(() => props.text ?? failureText(props.error, t))
</script>

<template>
  <UiAlert variant="destructive" role="alert">
    <CircleAlert />
    <UiAlertTitle class="line-clamp-none wrap-anywhere">{{ title ?? t('states.error.title') }}</UiAlertTitle>
    <UiAlertDescription class="min-w-0 wrap-anywhere">
      <p>{{ sentence }}</p>
      <!-- A button of its own type: the alert also stands inside forms. -->
      <UiButton
        v-if="canRetry"
        type="button"
        variant="outline"
        size="sm"
        class="mt-3 text-foreground"
        @click="emit('retry')"
      >
        <RefreshCw />
        {{ t('states.error.retry') }}
      </UiButton>
    </UiAlertDescription>
  </UiAlert>
</template>
