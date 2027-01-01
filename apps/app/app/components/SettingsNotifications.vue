<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { useMutation, useQuery } from '@pinia/colada'
import type { Schemas } from '@windkraft/api-client'

import { settingsLabels } from '#ui/settings'

const { t, locale } = useI18n()
const push = usePush()
onMounted(() => push.refresh())
const labels = computed(() => {
  const base = settingsLabels[locale.value]
  const state = push.state.value
  if (state === 'install' || state === 'unconfigured') {
    return { ...base, unsupported: t(`push.hint.${state}`) }
  }
  return base
})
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
const busy = computed(() => !current.value)

const pending = reactive({ quiet_hours: 0, away_until: 0 })
let writes = Promise.resolve()
function store(change: Partial<Schemas['NotificationPreferences']>, message: string) {
  const key = 'quiet_hours' in change ? 'quiet_hours' : 'away_until' in change ? 'away_until' : undefined
  if (key) pending[key]++
  writes = writes.then(async () => {
    try {
      await persist(change, message)
    } finally {
      if (key) pending[key]--
    }
  })
}

async function persist(change: Partial<Schemas['NotificationPreferences']>, message: string) {
  try {
    await save.mutateAsync(change)
    notify.success(t(message))
  } catch {
    // The mutation has told the person.
  }
}
</script>

<template>
  <CustomSettingsNotifications
    :labels="labels"
    :available="['on', 'off', 'denied'].includes(push.state.value)"
    :permission="push.state.value === 'denied' ? 'denied' : push.state.value === 'on' ? 'granted' : 'default'"
    :pending="push.busy.value"
    :model-value="push.state.value === 'on'"
    :error="push.failed.value ? t('push.hint.failed') : undefined"
    :success="t('push.hint.device')"
    @update:model-value="$event ? push.enable() : push.disable()"
  >
    <p class="text-sm text-muted-foreground">{{ t('settings.notifications.text') }}</p>
    <div class="flex flex-col gap-6">
      <ViewState
        v-if="status !== 'content' || preferences.error.value || withOrchestrator"
        :status="status"
        :error="preferences.error.value"
        shape="form"
        :count="1"
        @retry="preferences.refetch()"
      >
        <CustomSettingsRow v-if="withOrchestrator"
          ><template #control>
            <UiSwitch
              id="notify-orchestrator"
              :model-value="current?.include_orchestrator ?? false"
              :disabled="busy"
              @update:model-value="store({ include_orchestrator: $event }, 'settings.notifications.saved')"
          /></template>
          <UiFieldContent>
            <UiFieldLabel for="notify-orchestrator">{{
              t('settings.notifications.orchestrator')
            }}</UiFieldLabel>
            <UiFieldDescription>{{ t('settings.notifications.orchestratorText') }}</UiFieldDescription>
          </UiFieldContent>
        </CustomSettingsRow>
      </ViewState>
      <template v-if="current">
        <p class="text-sm text-muted-foreground">{{ t('settings.notifications.held') }}</p>
        <QuietHoursSetting
          :hours="current.quiet_hours"
          :pending="pending.quiet_hours > 0"
          :disabled="busy"
          @save="store({ quiet_hours: $event }, 'settings.notifications.quiet.saved')"
        />
        <AwaySetting
          :until="away"
          :pending="pending.away_until > 0"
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
    </div>
  </CustomSettingsNotifications>
</template>
