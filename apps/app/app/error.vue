<script setup lang="ts">
import type { NuxtError } from '#app'

// Shown when the app cannot start: no valid /config.json, or an API that cannot be reached.
const props = defineProps<{ error: NuxtError }>()
const { t } = useI18n()
const localePath = useLocalePath()

const texts = {
  settings: { title: 'errors.settings.title', text: 'errors.settings.text' },
  unreachable: { title: 'errors.unreachable.title', text: 'errors.unreachable.text' },
  page: { title: 'errors.page.title', text: 'errors.page.text' },
}
const kind = computed<keyof typeof texts>(() => {
  if (props.error.statusMessage === 'settings') return 'settings'
  if (props.error.statusMessage === 'unreachable') return 'unreachable'
  return 'page'
})
</script>

<template>
  <main id="main" class="mx-auto flex min-h-dvh max-w-md flex-col justify-center gap-4 p-4">
    <h1 class="text-lg font-semibold">{{ t(texts[kind].title) }}</h1>
    <p class="text-muted-foreground">{{ t(texts[kind].text) }}</p>
    <div class="flex flex-wrap gap-3">
      <BaseButton variant="primary" @click="reloadNuxtApp()">{{ t('states.error.retry') }}</BaseButton>
      <BaseLinkButton :to="localePath('/inbox')">{{ t('errors.toInbox') }}</BaseLinkButton>
    </div>
  </main>
</template>
