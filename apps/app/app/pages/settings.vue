<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
useHead({ title: () => t('nav.settings') })

const session = useSessionStore()

// The tab lives in the URL, so that a reload and a shared link show the same thing.
const tab = useQueryParam('tab')
const tabModel = computed({
  get: () => (tab.value === 'profiles' ? 'profiles' : 'general'),
  set: (value: string) => {
    tab.value = value === 'profiles' ? 'profiles' : null
  },
})
</script>

<template>
  <section class="flex max-w-3xl flex-col gap-6">
    <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('nav.settings') }}</h1>
    <UiTabs v-model="tabModel" class="w-full">
      <UiTabsList>
        <UiTabsTrigger value="general">{{ t('settings.tab.general') }}</UiTabsTrigger>
        <UiTabsTrigger value="profiles">{{ t('settings.tab.profiles') }}</UiTabsTrigger>
      </UiTabsList>
      <UiTabsContent value="general" class="flex flex-col gap-6 pt-4">
        <UiCard>
          <UiCardHeader>
            <h2 class="leading-none font-semibold">{{ t('settings.account') }}</h2>
            <UiCardDescription>{{ session.user?.github_login }}</UiCardDescription>
          </UiCardHeader>
        </UiCard>
        <SettingsSkills />
        <SettingsSuggestions />
        <SettingsScheduler />
        <SettingsTaskLimits />
        <SettingsProviders />
        <SettingsBudgets />
        <SettingsNotifications />
        <SettingsTokens />
        <SettingsAppearance />
      </UiTabsContent>
      <UiTabsContent value="profiles" class="pt-4">
        <SettingsProfiles />
      </UiTabsContent>
    </UiTabs>
  </section>
</template>
