<script setup lang="ts">
import { BookOpenText, Code } from '@lucide/vue'

// Name and links on the left, language and theme on the right. On a phone the switches wrap
// below the name, so nothing scrolls sideways.
const { t, locale, locales, setLocale } = useI18n()
const localePath = useLocalePath()
const links = useSiteLinks()

const language = computed({
  get: () => locale.value,
  set: (code: string) => {
    void setLocale(code as typeof locale.value)
  },
})
</script>

<template>
  <header class="sticky top-0 z-40 border-b bg-background">
    <div
      class="mx-auto flex w-full max-w-6xl flex-wrap items-center justify-between gap-x-6 gap-y-3 px-4 py-3 sm:px-6"
    >
      <div class="flex flex-wrap items-center gap-x-6 gap-y-2">
        <NuxtLink
          :to="localePath('/')"
          :aria-label="t('nav.home')"
          class="flex items-center gap-2 rounded-md font-semibold outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <RotorMark />
          {{ t('app.name') }}
        </NuxtLink>
        <nav :aria-label="t('nav.label')" class="flex items-center gap-1">
          <UiButton as-child variant="ghost" size="sm">
            <a :href="links.docs"><BookOpenText aria-hidden="true" />{{ t('nav.docs') }}</a>
          </UiButton>
          <UiButton as-child variant="ghost" size="sm">
            <a :href="links.repository"><Code aria-hidden="true" />{{ t('nav.github') }}</a>
          </UiButton>
        </nav>
      </div>
      <div class="flex items-center gap-2">
        <CustomLanguageSwitch
          v-model="language"
          :label="t('preferences.language')"
          :locales="locales.map((item) => ({ code: item.code, name: item.name ?? item.code }))"
        />
        <CustomThemeSwitch
          :label="t('preferences.theme')"
          :light-label="t('theme.light')"
          :dark-label="t('theme.dark')"
          :system-label="t('theme.system')"
        />
      </div>
    </div>
  </header>
</template>
