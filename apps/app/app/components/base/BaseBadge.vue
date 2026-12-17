<script setup lang="ts">
// Local stand-in for the badge of the shared UI library. It is replaced by the
// library badge, with the same props, in the step that wires the library in.
withDefaults(defineProps<{ tone?: 'neutral' | 'accent' | 'destructive' }>(), { tone: 'neutral' })
</script>

<template>
  <span class="base-badge" :data-tone="tone"><slot /></span>
</template>
