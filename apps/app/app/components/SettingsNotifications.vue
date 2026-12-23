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
const away = computed(() => runningAbsence(current.value?.away_until))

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
      <UiButton v-if="preferences.error.value" variant="outline" @click="preferences.refetch()">
        {{ t('states.error.retry') }}
      </UiButton>
      <UiField v-else orientation="horizontal" class="w-auto">
        <UiSwitch
          id="notify-operator"
          :model-value="current?.include_operator ?? false"
          :disabled="busy"
          @update:model-value="save.mutate({ include_operator: $event })"
        />
        <UiFieldLabel for="notify-operator">{{ t('settings.notifications.operator') }}</UiFieldLabel>
      </UiField>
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
