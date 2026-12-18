<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A window with a title bar for a picture or a piece of code. It holds no text of its own: the
// title comes from the caller. The three dots only decorate.
defineProps<{ title?: string }>()
</script>

<template>
  <div class="overflow-hidden rounded-xl border bg-card shadow-sm">
    <div class="flex items-center gap-3 border-b bg-muted/60 px-4 py-2.5">
      <span class="flex gap-1.5" aria-hidden="true">
        <span class="size-2.5 rounded-full bg-muted-foreground/30" />
        <span class="size-2.5 rounded-full bg-muted-foreground/30" />
        <span class="size-2.5 rounded-full bg-muted-foreground/30" />
      </span>
      <span v-if="title" class="min-w-0 truncate font-mono text-xs text-muted-foreground">{{ title }}</span>
    </div>
    <slot />
  </div>
</template>
