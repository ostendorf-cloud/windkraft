<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The old address of the guide about a runner host leads to the guide that took it over, in the
// language of the route. In the static export the redirect is a prerendered page with a meta
// refresh and a link, as for the root (pages/index.vue).
const localeLink = useDuxtLink()

await navigateTo(localeLink('/guides/add-a-host-with-one-command'), { redirectCode: 301 })
</script>

<template>
  <div />
</template>
