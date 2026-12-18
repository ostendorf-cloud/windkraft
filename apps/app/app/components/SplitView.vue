<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A list with an optional detail next to it. From the extra large width the
// detail sits beside the list. Below that it replaces the list.
defineProps<{ detail: boolean }>()
</script>

<template>
  <div class="grid items-start gap-6" :class="detail ? 'xl:grid-cols-[minmax(0,1fr)_32rem]' : ''">
    <div class="min-w-0" :class="detail ? 'max-xl:hidden' : ''">
      <slot />
    </div>
    <div v-if="detail" class="min-w-0">
      <slot name="detail" />
    </div>
  </div>
</template>
