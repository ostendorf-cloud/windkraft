<script setup lang="ts">
// Language and theme. The language switch keeps the user on the same page.
const { t, locale, locales, setLocale } = useI18n()
const colorMode = useColorMode()

const localeOptions = computed(() => locales.value.map((l) => ({ value: l.code, label: l.name ?? l.code })))
const themeOptions = computed(() => [
  { value: 'system', label: t('theme.system') },
  { value: 'light', label: t('theme.light') },
  { value: 'dark', label: t('theme.dark') },
])

const selectedLocale = computed({
  get: () => locale.value,
  set: (code: string) => {
    void setLocale(code as typeof locale.value)
  },
})
const selectedTheme = computed({
  get: () => colorMode.preference,
  set: (value: string) => {
    colorMode.preference = value
  },
})
</script>

<template>
  <div class="flex flex-col gap-3">
    <BaseSelect v-model="selectedLocale" :label="t('preferences.language')" :options="localeOptions" />
    <BaseSelect v-model="selectedTheme" :label="t('preferences.theme')" :options="themeOptions" />
  </div>
</template>
