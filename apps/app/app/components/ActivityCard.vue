<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One card of the Activity page: a title, what it counts and which filters it follows, then its content.
// The card has its own states, so a failed query leaves the other cards. The slot `above` shows in every state.
defineProps<{
  title: string
  text: string
  follows?: string
  status: ViewStatus
  /** Why the query failed. Leave it out while an answer is on the screen. */
  error?: unknown
}>()

const emit = defineEmits<{ retry: [] }>()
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
      <slot name="above" />
      <ViewState :status="status" :error="error" shape="chart" @retry="emit('retry')">
        <slot />
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
