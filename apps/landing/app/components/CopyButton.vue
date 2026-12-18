<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Check, Copy } from '@lucide/vue'

// Copies a text to the clipboard. The state "copied" shows for two seconds, as an icon and for
// screen readers as a status message.
const props = defineProps<{ text: string }>()
const { t } = useI18n()
const copied = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

async function copy() {
  try {
    await navigator.clipboard.writeText(props.text)
  } catch {
    return
  }
  copied.value = true
  clearTimeout(timer)
  timer = setTimeout(() => (copied.value = false), 2000)
}
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <UiButton
    variant="ghost"
    size="icon"
    class="size-8"
    :aria-label="t('copy.label')"
    :title="t('copy.label')"
    @click="copy"
  >
    <Check v-if="copied" class="text-primary" aria-hidden="true" />
    <Copy v-else aria-hidden="true" />
    <span class="sr-only" role="status">{{ copied ? t('copy.done') : '' }}</span>
  </UiButton>
</template>
