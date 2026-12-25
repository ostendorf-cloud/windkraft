<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft } from '@lucide/vue'
import type { RouteLocationRaw } from 'vue-router'

// The way back above the title of a detail page. It is moved left by its own padding, so that the arrow
// lines up with the title.
defineProps<{ to: RouteLocationRaw; label: string }>()
</script>

<template>
  <UiButton as-child variant="ghost" size="sm" class="-ml-2.5 self-start">
    <NuxtLink :to="to">
      <ArrowLeft />
      {{ label }}
    </NuxtLink>
  </UiButton>
</template>
