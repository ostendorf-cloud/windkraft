<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'

// A card in the right column of the overview. The heading leads to its page.
defineProps<{ title: string; to: RouteLocationRaw; status: ViewStatus; error?: unknown; emptyText: string }>()
const emit = defineEmits<{ retry: [] }>()
const id = useId()
</script>

<template>
  <section
    class="min-w-0 rounded-xl border bg-card px-4.5 py-4"
    :aria-labelledby="id"
    :aria-busy="status === 'loading'"
  >
    <h2 :id="id" class="text-[15px] font-semibold">
      <NuxtLink :to="to" class="underline-offset-4 hover:underline">{{ title }}</NuxtLink>
    </h2>
    <UiSkeleton v-if="status === 'loading'" class="mt-3 h-16" />
    <LoadError v-else-if="status === 'error'" class="mt-3" :error="error" @retry="emit('retry')" />
    <p v-else-if="status === 'empty'" class="mt-1 text-sm text-muted-foreground">{{ emptyText }}</p>
    <slot />
  </section>
</template>
