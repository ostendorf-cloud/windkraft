<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { TriangleAlert } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// What a person must change before runs start. Nothing shows while it loads or when nothing blocks.
const { t } = useI18n()
const localePath = useLocalePath()
const format = useFormat()
const query = useRunBlockersQuery()
const failed = computed(() => query.status.value === 'error' && !query.data.value)

type Blocker = Schemas['RunBlocker']

function sentence(b: Blocker): string {
  switch (b.kind) {
    case 'billing_unknown':
      return t('overview.blockers.billingUnknown', { account: b.account })
    case 'api_without_budget':
      return t('overview.blockers.apiWithoutBudget', { account: b.account })
    case 'capacity_without_account':
      return t('overview.blockers.capacityWithoutAccount', {
        runner: b.runner_name,
        program: t(`providers.name.${b.agent_type}`),
      })
    case 'runner_not_ready':
      return t('overview.blockers.runnerNotReady', {
        runner: b.runner_name,
        advice: t(`runner.notReady.advice.${b.not_ready?.cause}`),
      })
    case 'runner_disconnected':
      return t('overview.blockers.runnerDisconnected', {
        runner: b.runner_name,
        time: format.dateTime(b.since!),
      })
    case 'runner_outdated':
      return b.version
        ? t('overview.blockers.runnerOutdated', { runner: b.runner_name, version: b.version })
        : t('overview.blockers.runnerOutdatedNoVersion', { runner: b.runner_name })
  }
}

// The page where the entry is fixed. Budgets are a part of the settings.
function target(b: Blocker): { to: string; label: string } {
  switch (b.kind) {
    case 'api_without_budget':
      return { to: '/settings', label: t('overview.blockers.openSettings') }
    case 'runner_not_ready':
    case 'runner_disconnected':
    case 'runner_outdated':
      return { to: '/runners', label: t('overview.blockers.openRunners') }
    default:
      return { to: '/providers', label: t('overview.blockers.openProviders') }
  }
}

const items = computed(() =>
  (query.data.value?.items ?? []).map((b) => ({
    key: [b.kind, b.account, b.runner_id, b.agent_type].join(' '),
    text: sentence(b),
    // Text of the host: shown as plain text.
    reason: b.not_ready?.reason,
    ...target(b),
  })),
)
</script>

<template>
  <UiAlert v-if="failed" variant="destructive" role="alert">
    <UiAlertDescription>
      <p>{{ t('overview.blockers.failed') }}</p>
      <UiButton variant="outline" size="sm" class="mt-3" @click="query.refetch()">
        {{ t('states.error.retry') }}
      </UiButton>
    </UiAlertDescription>
  </UiAlert>
  <UiAlert v-else-if="items.length > 0" data-testid="overview-blockers">
    <TriangleAlert aria-hidden="true" />
    <UiAlertTitle>{{ t('overview.blockers.title') }}</UiAlertTitle>
    <UiAlertDescription>
      <ul class="flex w-full min-w-0 flex-col gap-2">
        <li v-for="item in items" :key="item.key" class="min-w-0 wrap-anywhere">
          <p>
            {{ item.text }}
            <NuxtLink :to="localePath(item.to)" class="font-medium underline underline-offset-4">{{
              item.label
            }}</NuxtLink>
          </p>
          <p v-if="item.reason" class="text-muted-foreground">{{ item.reason }}</p>
        </li>
      </ul>
    </UiAlertDescription>
  </UiAlert>
</template>
