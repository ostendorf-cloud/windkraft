<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The files of the site are named with the base path of the running site. The base path is a
// setting of the page and not of the bundle: static-server writes it into the HTML only.
const base = useRuntimeConfig().app.baseURL
// The stored choice of the install switch replaces the default after the page is mounted.
const { restore } = useInstallWay()
onMounted(restore)
useHead({
  link: [{ rel: 'icon', type: 'image/svg+xml', href: `${base}favicon.svg` }],
})
</script>

<template>
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>
