<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronRight, TriangleAlert } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// What a person must change before runs start, on the card of the accounts or of the runners. One line says how
// much it is, the reasons and the way to fix them open below it. Nothing shows while it loads or when nothing
// blocks.
const props = defineProps<{ about: 'accounts' | 'runners' }>()
const { t } = useI18n()
const localePath = useLocalePath()
const settingsLink = useSettingsLink()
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
function target(b: Blocker) {
  switch (b.kind) {
    case 'api_without_budget':
      return { to: settingsLink('budgets'), label: t('overview.blockers.openSettings') }
    case 'runner_not_ready':
    case 'runner_disconnected':
    case 'runner_outdated':
      return { to: localePath('/runners'), label: t('overview.blockers.openRunners') }
    default:
      return { to: localePath('/providers'), label: t('overview.blockers.openProviders') }
  }
}

const ofAccounts: Blocker['kind'][] = ['billing_unknown', 'api_without_budget']
const items = computed(() =>
  (query.data.value?.items ?? [])
    .filter((b) => ofAccounts.includes(b.kind) === (props.about === 'accounts'))
    .map((b) => ({
      key: [b.kind, b.account, b.runner_id, b.agent_type].join(' '),
      text: sentence(b),
      // Text of the host: shown as plain text.
      reason: b.not_ready?.reason,
      ...target(b),
    })),
)
const open = ref(false)
const id = useId()
</script>

<template>
  <!-- Both cards read the same list, so only the first one says that it failed. -->
  <LoadError
    v-if="failed && about === 'accounts'"
    :error="query.error.value"
    :title="t('overview.blockers.failed')"
    @retry="query.refetch()"
  />
  <div v-else-if="items.length > 0" class="text-sm" :data-testid="`overview-blockers-${about}`">
    <button
      type="button"
      class="flex min-h-6 items-center gap-1.5 rounded-sm text-left font-medium text-destructive outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      :aria-expanded="open"
      :aria-controls="open ? id : undefined"
      @click="open = !open"
    >
      <TriangleAlert class="size-4 shrink-0" aria-hidden="true" />
      {{ t('overview.blockers.count', { count: items.length }, items.length) }}
      <ChevronRight class="size-4 shrink-0" :class="open ? 'rotate-90' : ''" aria-hidden="true" />
    </button>
    <ul v-if="open" :id="id" class="mt-2 flex min-w-0 flex-col gap-2">
      <li v-for="item in items" :key="item.key" class="min-w-0 wrap-anywhere">
        <p>
          {{ item.text }}
          <NuxtLink :to="item.to" class="font-medium underline underline-offset-4">{{ item.label }}</NuxtLink>
        </p>
        <p v-if="item.reason" class="text-muted-foreground">{{ item.reason }}</p>
      </li>
    </ul>
  </div>
</template>
