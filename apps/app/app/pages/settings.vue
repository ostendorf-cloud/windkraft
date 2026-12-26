<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
useHead({ title: () => t('nav.settings') })

const session = useSessionStore()
const route = useRoute()
const tabParam = useQueryParam('tab')
const tab = computed(() => settingsTab(tabParam.value, route.hash))
// Replacing the query also drops the anchor, which would otherwise keep its tab open.
function choose(value: string | number) {
  tabParam.value = value === 'general' ? null : String(value)
}
useRevealCard(useTemplateRef('panels'))
</script>

<template>
  <ViewFrame :title="t('nav.settings')" width="reading">
    <!--
      Tabs split this page into parts that belong together. The open tab is in the address. Hidden panels
      stay mounted, so typed input, a shown secret and an error are still there on return. A new card gets
      its anchor here and in `settingsCards`. On a phone the tabs wrap, so all of them are visible.
    -->
    <UiTabs :model-value="tab" :unmount-on-hide="false" class="gap-4" @update:model-value="choose">
      <UiTabsList :aria-label="t('settings.tabs.label')" class="h-auto w-full flex-wrap sm:w-fit">
        <UiTabsTrigger v-for="value in settingsTabs" :key="value" :value="value" class="h-11 sm:h-7">
          {{ t(`settings.tabs.${value}`) }}
        </UiTabsTrigger>
      </UiTabsList>
      <div ref="panels">
        <UiTabsContent
          v-for="value in settingsTabs"
          :key="value"
          :value="value"
          class="flex flex-col gap-6 rounded-xl focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:outline-1 focus-visible:outline-ring"
        >
          <template v-if="value === 'general'">
            <UiCard id="account" class="scroll-mt-16 md:scroll-mt-12">
              <UiCardHeader>
                <h2 class="leading-none font-semibold">{{ t('settings.account') }}</h2>
                <UiCardDescription>{{ session.user?.github_login }}</UiCardDescription>
              </UiCardHeader>
            </UiCard>
            <SettingsAppearance id="appearance" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsNotifications id="notifications" class="scroll-mt-16 md:scroll-mt-12" />
          </template>
          <template v-else-if="value === 'work'">
            <SettingsScheduler id="scheduler" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsTaskLimits id="task-limits" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsSuggestions id="suggestions" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsDecisions id="global-decisions" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsOpinions id="opinions" class="scroll-mt-16 md:scroll-mt-12" />
          </template>
          <SettingsOrchestrator
            v-else-if="value === 'orchestrator'"
            id="orchestrator"
            class="scroll-mt-16 md:scroll-mt-12"
          />
          <template v-else-if="value === 'usage'">
            <SettingsBudgets id="budgets" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsUsageReview id="usage-review" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsUsageReporters id="usage-reporters" class="scroll-mt-16 md:scroll-mt-12" />
          </template>
          <template v-else>
            <SettingsRunnerLogin id="runner-login" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsSources id="sources" class="scroll-mt-16 md:scroll-mt-12" />
            <SettingsTokens id="api-tokens" class="scroll-mt-16 md:scroll-mt-12" />
          </template>
        </UiTabsContent>
      </div>
    </UiTabs>
  </ViewFrame>
</template>
