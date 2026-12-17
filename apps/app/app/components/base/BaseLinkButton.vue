<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'

// Local stand-in for a link that looks like a button. It is replaced by the
// shared UI library (button as a link) in the step that wires the library in.
// `to` is a route as it stands: build it with `useLocalePath()`.
withDefaults(
  defineProps<{
    to: RouteLocationRaw
    variant?: 'default' | 'primary' | 'ghost'
    size?: 'default' | 'icon'
  }>(),
  { variant: 'default', size: 'default' },
)
</script>

<template>
  <NuxtLink class="base-button" :to="to" :data-variant="variant" :data-size="size">
    <slot />
  </NuxtLink>
</template>
