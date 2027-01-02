<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The hosts are a view of Runners. An older link keeps its language, its filters, its open item and
// its place on the page.
definePageMeta({
  middleware: (to) =>
    navigateTo(
      {
        path: to.path.replace(/\/hosts\/?$/, '/runners'),
        query: { ...to.query, tab: 'hosts' },
        hash: to.hash,
      },
      { replace: true },
    ),
})
</script>

<template>
  <div />
</template>
