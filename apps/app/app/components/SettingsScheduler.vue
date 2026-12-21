<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Pause, Play } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The scheduler: paused or running, the slots and the running runs per agent type, the
// pauses after a usage limit and the accounts that spent their budget. Pausing asks first. Running runs finish.
const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const mutations = useAdminMutations()
const scheduler = useSchedulerQuery()

const confirming = ref(false)
const busy = ref(false)

async function set(paused: boolean) {
  busy.value = true
  try {
    await mutations.updateScheduler.mutateAsync(paused)
    notify.success(paused ? t('settings.scheduler.pausedDone') : t('settings.scheduler.resumedDone'))
  } catch (error) {
    notify.failure(error)
  } finally {
    busy.value = false
  }
}

/** The sentence of an account that a budget stops: a daily stop ends at midnight UTC, a monthly one with the month. */
function stopText(stop: Schemas['BudgetStop']): string {
  const values = {
    account: stop.account,
    spent: format.cost(stop.spent_usd),
    budget: format.cost(stop.budget_usd),
    time: format.dateTime(stop.until),
  }
  return stop.period === 'day'
    ? t('settings.scheduler.budgetUntilDay', values)
    : t('settings.scheduler.budgetUntil', values)
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('settings.scheduler.title') }}</h2>
      <UiCardDescription>{{ t('settings.scheduler.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <div v-if="scheduler.status.value === 'pending'" role="status" class="flex flex-col gap-2">
        <span class="sr-only">{{ t('states.loading') }}</span>
        <UiSkeleton class="h-10" />
        <UiSkeleton class="h-24" />
      </div>
      <UiAlert
        v-else-if="scheduler.status.value === 'error' && !scheduler.data.value"
        variant="destructive"
        role="alert"
      >
        <UiAlertDescription>
          <p>{{ t(describeFailure(scheduler.error.value).messageKey) }}</p>
          <UiButton variant="outline" size="sm" class="mt-3" @click="scheduler.refetch()">{{
            t('states.error.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <div v-else-if="scheduler.data.value" class="flex flex-col gap-6">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <p class="flex items-center gap-2 font-medium">
            <component :is="scheduler.data.value.paused ? Pause : Play" class="size-4" aria-hidden="true" />
            {{
              scheduler.data.value.paused ? t('settings.scheduler.paused') : t('settings.scheduler.running')
            }}
          </p>
          <UiButton v-if="scheduler.data.value.paused" :disabled="busy" @click="set(false)">
            <Play />
            {{ t('settings.scheduler.resume') }}
          </UiButton>
          <UiButton v-else variant="outline" :disabled="busy" @click="confirming = true">
            <Pause />
            {{ t('settings.scheduler.pause') }}
          </UiButton>
        </div>
        <p class="text-sm text-muted-foreground">
          {{
            t(
              'settings.scheduler.waiting',
              { count: scheduler.data.value.waiting },
              scheduler.data.value.waiting,
            )
          }}
        </p>

        <section :aria-label="t('settings.scheduler.slotsTitle')">
          <h3 class="mb-2 text-sm font-semibold">{{ t('settings.scheduler.slotsTitle') }}</h3>
          <p v-if="scheduler.data.value.agent_types.length === 0" class="text-sm text-muted-foreground">
            {{ t('settings.scheduler.noSlots') }}
          </p>
          <ul v-else class="flex flex-col gap-1 text-sm">
            <li
              v-for="item in scheduler.data.value.agent_types"
              :key="item.agent_type"
              class="flex justify-between gap-4"
            >
              <span class="font-mono">{{ item.agent_type }}</span>
              <span class="tabular-nums">
                {{ t('settings.scheduler.slotsOf', { running: item.running, slots: item.slots }) }}
              </span>
            </li>
          </ul>
        </section>

        <section :aria-label="t('settings.scheduler.limitsTitle')">
          <h3 class="mb-2 text-sm font-semibold">{{ t('settings.scheduler.limitsTitle') }}</h3>
          <p v-if="scheduler.data.value.limit_pauses.length === 0" class="text-sm text-muted-foreground">
            {{ t('settings.scheduler.noLimits') }}
          </p>
          <ul v-else class="flex flex-col gap-1 text-sm">
            <li
              v-for="pause in scheduler.data.value.limit_pauses"
              :key="`${pause.account}:${pause.agent_type}`"
            >
              {{
                t('settings.scheduler.limitUntil', {
                  account: pause.account,
                  type: pause.agent_type,
                  time: format.dateTime(pause.paused_until),
                })
              }}
            </li>
          </ul>
        </section>

        <section :aria-label="t('settings.scheduler.budgetsTitle')">
          <h3 class="mb-2 text-sm font-semibold">{{ t('settings.scheduler.budgetsTitle') }}</h3>
          <p v-if="scheduler.data.value.budget_stops.length === 0" class="text-sm text-muted-foreground">
            {{ t('settings.scheduler.noBudgetStops') }}
          </p>
          <ul v-else class="flex flex-col gap-1 text-sm">
            <li v-for="stop in scheduler.data.value.budget_stops" :key="stop.account">
              {{ stopText(stop) }}
            </li>
          </ul>
        </section>
      </div>
    </UiCardContent>
    <ConfirmDialog
      v-model:open="confirming"
      :title="t('settings.scheduler.pauseTitle')"
      :description="t('settings.scheduler.pauseLost')"
      :confirm-label="t('settings.scheduler.pause')"
      :cancel-label="t('dialog.cancel')"
      :destructive="false"
      :busy="busy"
      @confirm="set(true)"
    />
  </UiCard>
</template>
