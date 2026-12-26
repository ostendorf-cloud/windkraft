<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
useHead({ title: () => t('nav.settings') })

const session = useSessionStore()
</script>

<template>
  <ViewFrame :title="t('nav.settings')" width="reading">
    <UiCard>
      <UiCardHeader>
        <h2 class="leading-none font-semibold">{{ t('settings.account') }}</h2>
        <UiCardDescription>{{ session.user?.github_login }}</UiCardDescription>
      </UiCardHeader>
    </UiCard>
    <SettingsSuggestions />
    <SettingsDecisions />
    <SettingsOpinions />
    <SettingsUsageReview />
    <SettingsOrchestrator />
    <SettingsScheduler />
    <SettingsRunnerLogin />
    <SettingsTaskLimits />
    <SettingsBudgets />
    <SettingsNotifications />
    <SettingsSources />
    <SettingsTokens />
    <SettingsUsageReporters />
    <SettingsAppearance />
  </ViewFrame>
</template>
