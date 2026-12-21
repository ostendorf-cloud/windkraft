<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The mark of a provider. No vendor mark is stored: their terms do not clearly allow a third party to show it
// (see public/providers/README.md), so a neutral badge holds the initial of the product name. With `showName`
// the name stands beside it as text. Without it, the badge carries the name as its label.
const props = withDefaults(defineProps<{ provider: Schemas['AgentType']; showName?: boolean }>(), {
  showName: false,
})
const { t } = useI18n()
const name = computed(() => t(`providers.name.${props.provider}`))
</script>

<template>
  <span class="inline-flex items-center gap-2">
    <span
      class="inline-flex size-6 shrink-0 items-center justify-center rounded-md border bg-muted text-xs font-semibold text-foreground"
      :role="showName ? undefined : 'img'"
      :aria-label="showName ? undefined : name"
      :aria-hidden="showName ? 'true' : undefined"
      :data-provider="provider"
      >{{ logoInitial(name) }}</span
    >
    <span v-if="showName">{{ name }}</span>
  </span>
</template>
