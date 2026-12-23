<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { locale, t } = useI18n()
const instance = useInstanceQuery()
// The base path comes from the runtime config: the image builds with a placeholder and runs under a path.
const base = useRuntimeConfig().app.baseURL

useHead({
  htmlAttrs: { lang: locale },
  link: [
    { rel: 'icon', type: 'image/svg+xml', href: `${base}favicon.svg` },
    // For "Add to Home Screen": an iPhone gives web push only to an app there.
    { rel: 'manifest', href: `${base}manifest.json` },
    { rel: 'apple-touch-icon', href: `${base}icons/apple-touch-icon.png` },
  ],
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
