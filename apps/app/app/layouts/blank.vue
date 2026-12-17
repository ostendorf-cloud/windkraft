<script setup lang="ts">
// A page without a sidebar: language and theme sit at the top right.
const { t, locale, locales, setLocale } = useI18n()
useFocusMainHeading()

const language = computed({
  get: () => locale.value,
  set: (code: string) => {
    void setLocale(code as typeof locale.value)
  },
})
</script>

<template>
  <div class="min-h-dvh">
    <SkipLink />
    <header class="flex flex-wrap items-center justify-between gap-3 p-4">
      <span class="flex items-center gap-2 font-semibold">
        <RotorMark />
        {{ t('app.name') }}
      </span>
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
    </header>
    <main id="main" tabindex="-1" class="mx-auto w-full max-w-md p-4 outline-none md:pt-24">
      <slot />
    </main>
    <UiToaster />
  </div>
</template>
