<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The line at the top of every page. Left: what needs the person, only when something does, how many tasks
// are running, and a dot while work is in progress. Right: per provider the logo, the limit that will not
// last or has the least left, and when it resets. The spending budget is never shown here.
const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()
const paceText = usePaceText()

const waiting = useInboxCountQuery()
const scheduler = useSchedulerQuery()
const accounts = useProviderAccountsQuery()
const orchestrator = useOrchestratorQuery()
const silent = computed(() => orchestrator.data.value?.not_reacting ?? null)

// Reset times pass without an event: read again and count from a new "now" every minute.
const now = useNow()
watch(now, () => void accounts.refetch())

const left = computed(() =>
  statusLineLeft(agentCounts(waiting.data.value, scheduler.data.value), scheduler.data.value?.running_tasks),
)
const statuses = computed(() => providerStatuses(accounts.data.value?.items, now.value))

function text(status: ProviderStatus): string {
  if (status.kind === 'paused') return t('statusLine.paused', { time: format.dateTime(status.until) })
  if (status.kind === 'unavailable') return t('statusLine.unavailable')
  const left = format.percent(status.leftPercent ?? 0)
  return status.until
    ? t('statusLine.limit', { percent: left, time: format.duration(secondsUntil(status.until, now.value)) })
    : left
}
function limitName(window: string): string {
  const parsed = limitWindow(window)
  return t(`providers.limit.${parsed.key}`, { model: parsed.model })
}

function textColor(status: ProviderStatus): string {
  if (status.kind === 'paused') return 'text-destructive'
  if (status.kind === 'unavailable') return 'text-muted-foreground'
  return status.shown?.pace ? paceClasses[status.shown.pace].text : ''
}

function sentence(limit: Schemas['ProviderLimit'], provider: Schemas['AgentType']) {
  const { forecast, length, pace } = limitOutlook(limit, provider, now.value)
  return { text: paceText(forecast, length), color: pace ? paceClasses[pace].text : '' }
}

/** What a screen reader hears after the number: the account, the window and the sentence of the limit. */
function spokenDetail(status: ProviderStatus): string {
  if (!status.shown) return ''
  const { account, limit } = status.shown
  const { text } = sentence(limit, status.provider)
  return [account.name, limitName(limit.window), text].filter((part) => part !== '').join(', ')
}

// The popover names every limit with its own sentence.
const details = computed(() =>
  statuses.value.map((status) => ({
    ...status,
    spoken: spokenDetail(status),
    accounts: status.accounts.map((account) => ({
      ...account,
      limits: account.limits.map((limit) => ({ ...limit, pace: sentence(limit, status.provider) })),
    })),
  })),
)
</script>

<template>
  <div
    class="sticky top-0 z-10 flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b bg-background px-4 py-2 text-sm md:px-8"
    role="group"
    :aria-label="t('statusLine.label')"
    data-testid="status-line"
  >
    <div class="flex items-center gap-4">
      <NuxtLink
        v-if="left.needYou !== null"
        :to="localePath('/inbox')"
        class="inline-flex min-h-6 items-center whitespace-nowrap font-medium underline-offset-4 hover:underline"
      >
        {{ t('statusLine.needYou', { count: left.needYou ?? 0 }, left.needYou ?? 0) }}
      </NuxtLink>
      <NuxtLink
        v-if="silent"
        :to="localePath('/orchestrator')"
        class="inline-flex min-h-6 items-center font-medium text-destructive underline-offset-4 hover:underline"
        data-testid="status-orchestrator"
      >
        {{ silent.cause === 'daily_limit' ? t('statusLine.limitReached') : t('statusLine.notReacting') }}
      </NuxtLink>
      <NuxtLink
        v-if="left.running !== null"
        :to="localePath({ path: '/tasks', query: { state: runningTaskFilter } })"
        class="inline-flex min-h-6 items-center whitespace-nowrap tabular-nums text-muted-foreground underline-offset-4 hover:underline"
        :aria-label="t('statusLine.runningLabel', { count: left.running ?? 0 }, left.running ?? 0)"
        data-testid="status-running"
      >
        {{ t('statusLine.running', { count: left.running ?? 0 }, left.running ?? 0) }}
      </NuxtLink>
      <span
        v-if="left.working"
        class="inline-block size-2 animate-pulse rounded-full bg-primary motion-reduce:animate-none"
        role="img"
        :aria-label="t('statusLine.working')"
        data-testid="status-working"
      />
    </div>
    <ul class="flex flex-wrap items-center gap-x-4 gap-y-1">
      <li v-for="status in details" :key="status.provider">
        <UiPopover>
          <UiPopoverTrigger as-child>
            <button
              type="button"
              class="inline-flex min-h-6 items-center gap-1.5 rounded-md tabular-nums underline-offset-4 hover:underline"
              :data-testid="`status-${status.provider}`"
            >
              <ProviderLogo :provider="status.provider" class="[--logo-size:1rem]" />
              <span :class="textColor(status)">{{ text(status) }}</span>
              <span v-if="status.spoken" class="sr-only">{{ status.spoken }}</span>
            </button>
          </UiPopoverTrigger>
          <UiPopoverContent class="w-80 text-sm">
            <p class="mb-2 font-medium">{{ t(`providers.name.${status.provider}`) }}</p>
            <p v-if="status.kind === 'unavailable'" class="mb-2 text-muted-foreground">
              {{ t(`providers.limit.unavailable.${status.reason ?? 'not_reported'}`) }}
            </p>
            <ul class="flex flex-col gap-2">
              <li v-for="account in status.accounts" :key="account.name">
                <p class="font-mono">
                  {{ account.name }}
                  <span v-if="pausedUntil(account, now)" class="text-destructive">
                    · {{ t('statusLine.paused', { time: format.dateTime(pausedUntil(account, now)) }) }}
                  </span>
                </p>
                <ul class="text-muted-foreground">
                  <li v-for="limit in account.limits" :key="limit.window">
                    {{ limitName(limit.window) }}:
                    <template v-if="limitCounts(limit, now) && limit.left_percent !== null">
                      {{ t('providers.limit.left', { percent: format.percent(limit.left_percent) }) }}
                      <template v-if="limit.resets_at">
                        ·
                        {{
                          t('providers.limit.resets', {
                            time: format.duration(secondsUntil(limit.resets_at, now)),
                          })
                        }}
                      </template>
                    </template>
                    <template v-else>{{
                      t(`providers.limit.unavailable.${limit.unavailable ?? 'not_reported'}`)
                    }}</template>
                    <span v-if="limit.pace.text" class="block" :class="limit.pace.color">{{
                      limit.pace.text
                    }}</span>
                  </li>
                </ul>
              </li>
            </ul>
          </UiPopoverContent>
        </UiPopover>
      </li>
    </ul>
  </div>
</template>
