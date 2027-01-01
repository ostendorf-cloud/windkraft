<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import { Plus } from '@lucide/vue'

// One provider: its mark and name, the program, its accounts and the button that adds one.
defineProps<{
  provider: Schemas['AgentType']
  accounts: Schemas['ProviderAccount'][]
  runners: Schemas['Runner'][]
}>()
const emit = defineEmits<{
  add: []
  edit: [account: Schemas['ProviderAccount'], opener: HTMLElement]
  remove: [account: Schemas['ProviderAccount'], opener: HTMLElement]
  signIn: [runner: Schemas['Runner'], agentType: Schemas['AgentType'], account: string]
}>()
const { t } = useI18n()
</script>

<template>
  <UiCard :data-testid="`provider-${provider}`" class="min-w-0">
    <UiCardHeader data-layout-column>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h2 class="flex items-center gap-2 leading-none font-semibold">
          <ProviderLogo :provider="provider" />
          <span>{{
            t('providers.card.title', {
              vendor: t(`providers.vendor.${provider}`),
              program: t(`signIn.agent.${provider}`),
            })
          }}</span>
        </h2>
        <UiButton variant="outline" size="sm" @click="emit('add')">
          <Plus />
          {{ t('providers.card.add') }}
          <span class="sr-only">{{ t(`signIn.agent.${provider}`) }}</span>
        </UiButton>
      </div>
      <UiCardDescription v-if="accounts.length === 0">{{ t('providers.card.none') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent v-if="accounts.length" class="flex flex-col gap-4">
      <ProviderAccountRow
        v-for="account in accounts"
        :key="account.name"
        :account="account"
        :runners="runners"
        @edit="emit('edit', account, $event)"
        @remove="emit('remove', account, $event)"
        @sign-in="(runner, type, name) => emit('signIn', runner, type, name)"
      />
    </UiCardContent>
  </UiCard>
</template>
