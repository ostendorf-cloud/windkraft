<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The board is a view of Tasks. An older link keeps its language, its filters, its open item and
// its place on the page.
definePageMeta({
  middleware: (to) =>
    navigateTo(
      {
        path: to.path.replace(/\/board\/?$/, '/tasks'),
        query: { ...to.query, view: 'board' },
        hash: to.hash,
      },
      { replace: true },
    ),
})
</script>

<template>
  <div />
</template>
