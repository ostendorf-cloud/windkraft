<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A code snippet in a window with a title and a copy button. The text scrolls inside the block,
// so a long line never widens the page.
withDefaults(defineProps<{ code: string; title?: string; prompt?: boolean }>(), {
  title: undefined,
  prompt: false,
})
</script>

<template>
  <div class="overflow-hidden rounded-xl border bg-card shadow-sm">
    <div class="flex items-center justify-between gap-3 border-b bg-muted/60 py-1 pr-1.5 pl-4">
      <span class="flex items-center gap-3">
        <span class="flex gap-1.5" aria-hidden="true">
          <span class="size-2.5 rounded-full bg-muted-foreground/30" />
          <span class="size-2.5 rounded-full bg-muted-foreground/30" />
          <span class="size-2.5 rounded-full bg-muted-foreground/30" />
        </span>
        <span v-if="title" class="min-w-0 truncate font-mono text-xs text-muted-foreground">{{ title }}</span>
      </span>
      <CopyButton :text="code" />
    </div>
    <pre
      class="overflow-x-auto p-4 font-mono text-sm leading-relaxed sm:p-5"
      tabindex="0"
    ><code><span v-if="prompt" class="select-none text-muted-foreground">$ </span>{{ code }}</code></pre>
  </div>
</template>
