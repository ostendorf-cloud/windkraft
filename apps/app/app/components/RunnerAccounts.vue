<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The account each agent program of a runner is signed in to, one line each. A program without an account
// starts no run, and the line links to where one is put on.
defineProps<{
  capacity: Schemas['RunnerCapacityState'][]
  /** Shows the slots of each program too. */
  slots?: boolean
}>()

const { t } = useI18n()
const localePath = useLocalePath()
</script>

<template>
  <ul
    class="flex min-w-0 flex-col gap-1 text-sm"
    :aria-label="t('runner.accounts.list')"
    data-testid="runner-accounts"
  >
    <li v-for="item in capacity" :key="item.agent_type" class="wrap-anywhere">
      <span class="font-medium">{{ t(`signIn.agent.${item.agent_type}`) }}:</span>
      {{ ' ' }}
      <span v-if="item.account !== null">{{ item.account }}</span>
      <template v-else>
        <span class="text-destructive">{{ t('runner.accounts.none') }}</span>
        {{ ' · ' }}
        <NuxtLink :to="localePath('/providers')" class="underline underline-offset-4">{{
          t('runner.accounts.put')
        }}</NuxtLink>
      </template>
      <span v-if="slots" class="text-muted-foreground"> · {{ t('runner.accounts.slots', item.slots) }}</span>
    </li>
  </ul>
</template>
