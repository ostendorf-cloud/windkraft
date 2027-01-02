<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { NuxtError } from '#app'

// Shown when the app cannot start (no valid /config.json, or an API that cannot be reached), for an address that
// leads nowhere and for an unexpected error. An app that cannot start offers only "Try again", an address that
// leads nowhere only the overview, because asking again cannot help there.
const props = defineProps<{ error: NuxtError }>()
const { t } = useI18n()
const localePath = useLocalePath()

type Kind = 'settings' | 'unreachable' | 'missing' | 'page'
const kind = computed<Kind>(() => {
  if (props.error.statusMessage === 'settings') return 'settings'
  if (props.error.statusMessage === 'unreachable') return 'unreachable'
  if (props.error.status === 404) return 'missing'
  return 'page'
})

// The keys are declared with messageKey, so that the i18n check can see them.
const titles: Record<Kind, string> = {
  settings: messageKey('errors.settings.title'),
  unreachable: messageKey('errors.unreachable.title'),
  missing: messageKey('errors.missing.title'),
  page: messageKey('errors.page.title'),
}
const texts: Record<Kind, string> = {
  settings: messageKey('errors.settings.text'),
  unreachable: messageKey('errors.unreachable.text'),
  missing: messageKey('errors.missing.text'),
  page: messageKey('errors.page.text'),
}
useHead({ title: () => t(titles[kind.value]) })
</script>

<template>
  <div class="fixed top-3 right-3 z-50 flex items-center gap-1 sm:top-4 sm:right-4">
    <LocaleMenu />
    <ColorModeButton />
  </div>
  <main id="main" class="mx-auto flex min-h-dvh max-w-md flex-col justify-center gap-4 p-4">
    <h1 class="text-xl font-semibold">{{ t(titles[kind]) }}</h1>
    <p class="text-muted-foreground">{{ t(texts[kind]) }}</p>
    <div class="flex flex-wrap gap-3">
      <UiButton v-if="kind !== 'missing'" @click="reloadNuxtApp()">{{ t('states.error.retry') }}</UiButton>
      <UiButton
        v-if="kind === 'missing' || kind === 'page'"
        as-child
        :variant="kind === 'missing' ? 'default' : 'outline'"
      >
        <a :href="localePath('/')">{{ t('errors.toOverview') }}</a>
      </UiButton>
    </div>
  </main>
</template>
