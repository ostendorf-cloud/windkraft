<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One horizontal bar as SVG, 0 to 100 percent of the track. The number beside it says the same.
defineProps<{ width: number; color: string }>()
</script>

<template>
  <svg viewBox="0 0 100 8" preserveAspectRatio="none" class="h-2 w-full" aria-hidden="true" focusable="false">
    <rect x="0" y="0" width="100" height="8" rx="2" class="fill-muted" />
    <rect x="0" y="0" :width="width" height="8" rx="2" :fill="color" />
  </svg>
</template>
