<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { useMutation, useQuery } from '@pinia/colada'

const { t } = useI18n()
const { $api } = useNuxtApp()
const notify = useNotify()
const preferences = useQuery({
  key: () => ['notifications'],
  query: async ({ signal }) => (await $api.GET('/me/notifications', { signal })).data,
})
const save = useMutation({
  mutation: async (include: boolean) => {
    await $api.PUT('/me/notifications', { body: { include_operator: include } })
    await preferences.refetch()
  },
  onError: (error) => notify.failure(error),
})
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
          :model-value="preferences.data.value?.include_operator ?? false"
          :disabled="!preferences.data.value || save.isLoading.value"
          @update:model-value="save.mutate"
        />
        <UiFieldLabel for="notify-operator">{{ t('settings.notifications.operator') }}</UiFieldLabel>
      </UiField>
      <PushDeviceSetting />
      <WebhookSetting />
    </UiCardContent>
  </UiCard>
</template>
