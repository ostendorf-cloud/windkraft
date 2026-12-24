<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
useHead({ title: () => t('nav.settings') })

const session = useSessionStore()
</script>

<template>
  <section class="flex max-w-3xl flex-col gap-6">
    <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('nav.settings') }}</h1>
    <div class="flex flex-col gap-6">
      <UiCard>
        <UiCardHeader>
          <h2 class="leading-none font-semibold">{{ t('settings.account') }}</h2>
          <UiCardDescription>{{ session.user?.github_login }}</UiCardDescription>
        </UiCardHeader>
      </UiCard>
      <SettingsSuggestions />
      <SettingsConversation />
      <SettingsOpinions />
      <SettingsOrchestrator />
      <SettingsScheduler />
      <SettingsRunnerLogin />
      <SettingsTaskLimits />
      <SettingsBudgets />
      <SettingsNotifications />
      <SettingsSources />
      <SettingsTokens />
      <SettingsAppearance />
    </div>
  </section>
</template>
