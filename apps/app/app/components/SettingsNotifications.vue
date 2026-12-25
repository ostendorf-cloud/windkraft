<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { useMutation, useQuery } from '@pinia/colada'
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const { $api } = useNuxtApp()
const notify = useNotify()
const preferences = useQuery({
  key: () => ['notifications'],
  query: async ({ signal }) => (await $api.GET('/me/notifications', { signal })).data,
})
const current = computed(() => preferences.data.value)
const status = useViewState(preferences, () => (preferences.data.value ? 1 : 0))
const away = computed(() => runningAbsence(current.value?.away_until))

// While the orchestrator is off nothing is with it, so there is nothing to choose.
const orchestrator = useOrchestratorQuery()
const withOrchestrator = computed(
  () => orchestrator.status.value !== 'pending' && orchestrator.data.value?.mode !== 'off',
)
// Every save sends the whole object: what the server holds, with the change.
const save = useMutation({
  mutation: async (change: Partial<Schemas['NotificationPreferences']>) => {
    const before = current.value
    if (!before) return
    await $api.PUT('/me/notifications', {
      body: { ...before, away_until: runningAbsence(before.away_until), ...change },
    })
    await preferences.refetch()
  },
  onError: (error) => notify.failure(error),
})
const busy = computed(() => !current.value || save.isLoading.value)

async function store(change: Partial<Schemas['NotificationPreferences']>, message: string) {
  try {
    await save.mutateAsync(change)
    notify.success(t(message))
  } catch {
    // The mutation has told the person.
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.notifications.title') }}</h2>
      <UiCardDescription>{{ t('settings.notifications.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-6">
      <ViewState
        v-if="status !== 'content' || preferences.error.value || withOrchestrator"
        :status="status"
        :error="preferences.error.value"
        shape="form"
        :count="1"
        @retry="preferences.refetch()"
      >
        <UiField v-if="withOrchestrator" orientation="horizontal" class="w-auto">
          <UiSwitch
            id="notify-orchestrator"
            :model-value="current?.include_orchestrator ?? false"
            :disabled="busy"
            @update:model-value="save.mutate({ include_orchestrator: $event })"
          />
          <UiFieldContent>
            <UiFieldLabel for="notify-orchestrator">{{
              t('settings.notifications.orchestrator')
            }}</UiFieldLabel>
            <UiFieldDescription>{{ t('settings.notifications.orchestratorText') }}</UiFieldDescription>
          </UiFieldContent>
        </UiField>
      </ViewState>
      <PushDeviceSetting />
      <template v-if="current">
        <p class="text-sm text-muted-foreground">{{ t('settings.notifications.held') }}</p>
        <QuietHoursSetting
          :hours="current.quiet_hours"
          :disabled="busy"
          @save="store({ quiet_hours: $event }, 'settings.notifications.quiet.saved')"
        />
        <AwaySetting
          :until="away"
          :disabled="busy"
          @save="
            store(
              { away_until: $event },
              $event ? 'settings.notifications.away.saved' : 'settings.notifications.away.ended',
            )
          "
        />
      </template>
      <WebhookSetting />
    </UiCardContent>
  </UiCard>
</template>
