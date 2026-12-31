<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { settingsLabels } from '#ui/settings'

definePageMeta({ settingsFrame: true })
const { t, locale } = useI18n()
const labels = computed(() => settingsLabels[locale.value])
useHead({ title: () => labels.value.account })
const session = useSessionStore()
const { languages, language } = useAppearance()
const route = useRoute()
function focusSection() {
  if (route.hash === '#appearance') document.getElementById('appearance')?.focus()
  if (route.hash === '#account') document.querySelector<HTMLElement>('#account h1')?.focus()
}
onMounted(focusSection)
watch(() => route.hash, focusSection, { flush: 'post' })
</script>

<template>
  <CustomAccountPage
    id="account"
    data-testid="page-frame"
    :labels="{
      ...labels,
      title: labels.account,
      signIn: labels.account,
      devices: labels.account,
      close: t('dialog.close'),
    }"
    :profile="
      session.user
        ? {
            id: session.user.github_login,
            name: session.user.name || session.user.github_login,
            detail: session.user.name ? session.user.github_login : undefined,
            pictureUrl: session.user.avatar_url,
          }
        : undefined
    "
    :panels="{ 'api-keys': { label: t('settings.tokens.title'), summary: t('settings.tokens.text') } }"
  >
    <template #appearance>
      <div id="appearance" tabindex="-1" class="divide-y">
        <CustomSettingsRow>
          {{ labels.language }}
          <template #control
            ><CustomLanguageSwitch v-model="language" show-name :locales="languages" :label="labels.language"
          /></template>
        </CustomSettingsRow>
        <CustomSettingsRow>
          {{ labels.theme }}
          <template #control
            ><CustomThemeSwitch
              show-name
              :label="labels.theme"
              :light-label="labels.light"
              :dark-label="labels.dark"
              :system-label="labels.system"
          /></template>
        </CustomSettingsRow>
      </div>
    </template>
    <template #api-keys><SettingsTokens id="api-tokens" /></template>
  </CustomAccountPage>
</template>
