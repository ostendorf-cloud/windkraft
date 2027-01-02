<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronRight } from '@lucide/vue'

// A part of a panel that opens below its title. What it holds is read only once it is open.
defineProps<{ title: string; level: 'h2' | 'h3' }>()
const open = defineModel<boolean>('open', { default: false })
const id = useId()
</script>

<template>
  <section :aria-label="title">
    <component :is="level">
      <button
        type="button"
        class="flex min-h-6 items-center gap-1 rounded-sm text-sm font-semibold text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
        :aria-expanded="open"
        :aria-controls="open ? id : undefined"
        @click="open = !open"
      >
        <ChevronRight
          class="size-4 transition-transform motion-reduce:transition-none"
          :class="open ? 'rotate-90' : ''"
          aria-hidden="true"
        />
        {{ title }}
      </button>
    </component>
    <div v-if="open" :id="id" class="mt-3 min-w-0"><slot /></div>
  </section>
</template>
