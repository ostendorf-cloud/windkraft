<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Check } from '@lucide/vue'

// The recommendation of the agent under a question: the text, and a button that takes it. For a
// text question the text is the answer, for a choice question it is the reason for the options.
defineProps<{ text: string }>()
defineEmits<{ use: [] }>()

const { t } = useI18n()
</script>

<template>
  <UiItem variant="muted" size="sm">
    <UiItemContent>
      <UiItemTitle>{{ t('respond.recommended') }}</UiItemTitle>
      <UiItemDescription class="line-clamp-none whitespace-pre-wrap">{{ text }}</UiItemDescription>
    </UiItemContent>
    <UiItemActions>
      <UiButton
        type="button"
        variant="outline"
        size="sm"
        class="h-auto min-h-8 max-w-full py-1 whitespace-normal"
        @click="$emit('use')"
      >
        <Check />
        {{ t('respond.useThis') }}
      </UiButton>
    </UiItemActions>
  </UiItem>
</template>
