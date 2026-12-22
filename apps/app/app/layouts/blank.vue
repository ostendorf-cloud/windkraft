<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A page without a sidebar: no bar at the top. Language and color mode float small at the top right.
const { t } = useI18n()
useFocusMainHeading()
</script>

<template>
  <div class="min-h-dvh">
    <SkipLink />
    <div class="fixed top-3 right-3 z-50 flex items-center gap-1 sm:top-4 sm:right-4">
      <LocaleMenu />
      <ColorModeButton />
    </div>
    <main id="main" tabindex="-1" class="mx-auto w-full max-w-md p-4 pt-20 outline-none md:pt-28">
      <p class="mb-8 flex items-center gap-2 font-semibold">
        <RotorMark />
        {{ t('app.name') }}
        <InstanceBadge />
      </p>
      <slot />
    </main>
    <UiToaster />
  </div>
</template>
