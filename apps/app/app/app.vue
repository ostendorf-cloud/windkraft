<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { locale, t } = useI18n()
const instance = useInstanceQuery()

useHead({
  htmlAttrs: { lang: locale },
  // The base path comes from the runtime config: the image builds with a placeholder and runs under a path.
  link: [{ rel: 'icon', type: 'image/svg+xml', href: `${useRuntimeConfig().app.baseURL}favicon.svg` }],
})
// A new input when the label arrives, so that the head renders the title again.
useHead(
  computed(() => {
    const label = instance.data.value?.label
    return { titleTemplate: (title?: string) => documentTitle(title, t('app.name'), label) }
  }),
)
</script>

<template>
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>
