<script setup lang="ts">
// The root of a locale has no content of its own.
const localePath = useLocalePath()
await navigateTo(localePath('/inbox'), { replace: true })
</script>

<template>
  <div />
</template>
