<script setup lang="ts">
// The first stop of the keyboard: jumps over the navigation to the content.
const { t } = useI18n()
</script>

<template>
  <a
    href="#main"
    class="fixed top-2 left-2 z-30 -translate-y-20 rounded-control border border-border-strong bg-background px-4 py-2 text-sm focus:translate-y-0"
  >
    {{ t('a11y.skip') }}
  </a>
</template>
