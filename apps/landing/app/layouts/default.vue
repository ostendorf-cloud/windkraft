<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { productName } from '../../shared/product'

const { t, locale, locales, setLocale } = useI18n()
const localePath = useLocalePath()
const links = useSiteLinks()
const languages = computed(() => locales.value.map(({ code, name }) => ({ code, name: name ?? code })))
const current = computed(() => languages.value.find(({ code }) => code === locale.value))

function chooseLanguage(code: string) {
  const language = languages.value.find((item) => item.code === code)
  if (language) void setLocale(language.code)
}
</script>

<template>
  <div class="min-h-dvh">
    <SkipLink />
    <CustomSiteHeader
      :home-to="localePath('/')"
      :home-label="t('nav.home')"
      :nav-label="t('nav.label')"
      :docs-url="links.docs ?? ''"
      :docs-label="t('nav.docs')"
      :locales="languages"
      :model-value="locale"
      :language-label="t('preferences.languageCurrent', { name: current?.name ?? locale })"
      :theme-label="t('preferences.theme')"
      :light-label="t('theme.light')"
      :dark-label="t('theme.dark')"
      :system-label="t('theme.system')"
      @update:model-value="chooseLanguage"
    >
      <template #logo>
        <span class="flex items-center gap-2"><RotorMark />{{ productName }}</span>
      </template>
      <template #controls>
        <UiButton
          v-for="url in links.repository ? [links.repository] : []"
          :key="url"
          as-child
          variant="ghost"
          size="icon"
        >
          <a :href="url" :aria-label="t('nav.repository')" :title="t('nav.repository')">
            <GithubMark />
          </a>
        </UiButton>
      </template>
    </CustomSiteHeader>
    <main id="main" tabindex="-1" class="outline-none">
      <slot />
    </main>
    <SiteFooter />
  </div>
</template>
