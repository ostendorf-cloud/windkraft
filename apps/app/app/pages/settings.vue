<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { settingsLabels, type SettingsGroup } from '#ui/settings'

definePageMeta({
  settingsFrame: true,
  middleware: (to) => {
    const target = accountDestination(useLocalePath()('/account'), to.hash)
    if (target) return navigateTo(target, { replace: true })
  },
})
const { t, locale } = useI18n()
const labels = computed(() => settingsLabels[locale.value])
useHead({ title: () => labels.value.title })
const orchestratorBusy = ref(false)
const groups = computed<SettingsGroup[]>(() =>
  Object.entries(settingsInventory).map(([id, cards]) => ({
    id,
    cards,
    label: id === 'general' ? labels.value.general : t(`settings.tabs.${id}`),
  })),
)
const cardLabels = computed(() => ({
  scheduler: t('settings.scheduler.title'),
  'task-limits': t('settings.limits.title'),
  suggestions: t('settings.suggestions.title'),
  'global-decisions': t('settings.decisions.title'),
  opinions: t('settings.opinions.title'),
  orchestrator: t('orchestrator.name'),
  'orchestrator-authority': t('orchestrator.settings.authority'),
  'orchestrator-controls': t('orchestrator.settings.controls'),
  budgets: t('settings.budgets.title'),
  'usage-review': t('settings.usageReview.title'),
  'usage-reporters': t('settings.reporters.title'),
  'runner-login': t('settings.runnerLogin.title'),
  sources: t('source.title'),
}))
</script>

<template>
  <CustomSettingsPage
    class="pt-1 [&_h1]:outline-none"
    data-testid="page-frame"
    :labels="labels"
    app-only
    :description="t('settings.changes')"
    :groups="groups"
    :card-labels="cardLabels"
  >
    <template #notifications><SettingsNotifications /></template>
    <template #scheduler><SettingsScheduler /></template>
    <template #task-limits><SettingsTaskLimits /></template>
    <template #suggestions><SettingsSuggestions /></template>
    <template #global-decisions><SettingsDecisions /></template>
    <template #opinions><SettingsOpinions /></template>
    <template #orchestrator><SettingsOrchestrator v-model:busy="orchestratorBusy" /></template>
    <template #orchestrator-authority><SettingsAuthority v-model:busy="orchestratorBusy" /></template>
    <template #orchestrator-controls
      ><SettingsOrchestratorControls v-model:busy="orchestratorBusy"
    /></template>
    <template #budgets><SettingsBudgets /></template>
    <template #usage-review><SettingsUsageReview /></template>
    <template #usage-reporters><SettingsUsageReporters /></template>
    <template #runner-login><SettingsRunnerLogin /></template>
    <template #sources><SettingsSources /></template>
  </CustomSettingsPage>
</template>
