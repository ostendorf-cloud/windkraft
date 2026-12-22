<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'

// Says that a search has more matches than the page shows, and offers them: a
// link with `to`, a button without it.
defineProps<{ count: number; text: string; action: string; to?: RouteLocationRaw }>()
const emit = defineEmits<{ show: [] }>()
</script>

<template>
  <div v-if="count > 0" role="status" class="flex flex-wrap items-center justify-center gap-2 text-sm">
    <span class="text-muted-foreground">{{ text }}</span>
    <UiButton v-if="to" as-child variant="outline" size="sm">
      <NuxtLink :to="to">{{ action }}</NuxtLink>
    </UiButton>
    <UiButton v-else variant="outline" size="sm" @click="emit('show')">{{ action }}</UiButton>
  </div>
</template>
