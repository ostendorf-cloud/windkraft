<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Each provider account with its tokens and cost in the range, its family and the last reading of its quota.
// The limits block reads through `accountWindows` only, so that more windows with a reset time need no change here.
const props = defineProps<{
  /** The accounts of the server, or `null` while they are not there (the usage still shows). */
  accounts: Schemas['ProviderAccount'][] | null
  usage: UsageLine[]
  /** Why the accounts could not be loaded. */
  accountsError?: unknown
  /** The state of the read of the usage of each account. */
  status: ViewStatus
  error?: unknown
  /** The account of the filter: only this one shows. Empty shows all. */
  only?: string | null
}>()
const emit = defineEmits<{ retry: []; retryAccounts: [] }>()

const { t } = useI18n()
const format = useFormat()
const paceText = usePaceText()
const now = useNow()

const rows = computed(() => {
  const used = new Map(props.usage.map((line) => [line.key, line]))
  const all = new Set([...(props.accounts ?? []).map((a) => a.name), ...used.keys()])
  const names = props.only ? new Set([...all].filter((name) => name === props.only)) : all
  const byName = new Map((props.accounts ?? []).map((a) => [a.name, a]))
  return [...names]
    .sort((a, b) => (used.get(b)?.tokens ?? 0) - (used.get(a)?.tokens ?? 0) || a.localeCompare(b))
    .map((name) => {
      const account = byName.get(name) ?? null
      const line = used.get(name) ?? null
      const family = familyKey(account?.family ?? null)
      return {
        name,
        family,
        tokens: line?.tokens ?? 0,
        cost: line?.cost ?? 0,
        estimated: line !== null && costIsEstimated(line.sums),
        windows: account
          ? accountWindows(account).map((w) => {
              const outlook = limitOutlook(w, account.provider, now.value)
              return {
                ...w,
                colors: outlook.pace ? paceClasses[outlook.pace] : null,
                sentence: paceText(outlook.forecast, outlook.length),
              }
            })
          : [],
        known: account !== null,
      }
    })
})

function windowName(window: string): string {
  const parsed = limitWindow(window)
  return t(`providers.limit.${parsed.key}`, { model: parsed.model })
}
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-accounts">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.accounts.title') }}</h2>
      <UiCardDescription>{{ t('usage.accounts.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent class="flex flex-col gap-3">
      <LoadError
        v-if="accountsError"
        :error="accountsError"
        :title="t('usage.accounts.failed')"
        @retry="emit('retryAccounts')"
      />
      <ViewState :status="status" :error="error" shape="chart" @retry="emit('retry')">
        <p v-if="rows.length === 0" class="text-sm text-muted-foreground" role="status">
          {{ t('usage.accounts.none') }}
        </p>
        <ul v-else class="grid gap-3 md:grid-cols-2">
          <li
            v-for="row in rows"
            :key="row.name"
            class="flex flex-col gap-2 rounded-lg border p-3"
            data-testid="usage-account"
          >
            <div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
              <span class="min-w-0 font-medium wrap-anywhere">{{ row.name || t('usage.noAccount') }}</span>
              <span v-if="row.name" class="flex items-center gap-1.5 text-xs text-muted-foreground">
                <span
                  class="inline-block size-2 rounded-full"
                  :style="{ backgroundColor: familyColor(row.family) }"
                  aria-hidden="true"
                />
                {{ row.known ? t(`usage.family.${row.family}`) : t('usage.unknownProvider') }}
              </span>
            </div>
            <p class="text-sm text-muted-foreground tabular-nums">
              {{
                t('usage.summary.line', { tokens: format.number(row.tokens), cost: format.cost(row.cost) })
              }}
              <span v-if="row.estimated" class="block text-xs">{{ t('usage.estimated') }}</span>
            </p>
            <div v-if="row.name" class="flex flex-col gap-1" data-testid="usage-quota">
              <template v-if="row.windows.length > 0">
                <div v-for="w in row.windows" :key="w.window" class="flex flex-col gap-1">
                  <span class="text-sm tabular-nums">
                    {{ windowName(w.window) }}:
                    <template v-if="w.left_percent !== null">
                      <span :class="w.colors?.text">{{
                        t('usage.quota.left', { percent: format.percent(w.left_percent) })
                      }}</span>
                      <span v-if="w.resets_at" class="text-muted-foreground">
                        · {{ t('usage.quota.resets', { time: format.dateTime(w.resets_at) }) }}
                      </span>
                    </template>
                    <span v-else class="text-muted-foreground">
                      {{ t(`providers.limit.unavailable.${w.unavailable ?? 'not_reported'}`) }}
                    </span>
                  </span>
                  <UsageBar
                    v-if="w.left_percent !== null"
                    :width="w.left_percent"
                    :color="w.colors?.fill ?? 'var(--usage-cache-read)'"
                  />
                  <span v-if="w.sentence" class="text-sm" :class="w.colors?.text">{{ w.sentence }}</span>
                  <span class="text-xs text-muted-foreground">
                    {{ t('usage.quota.observed', { time: format.dateTime(w.observed_at) }) }}
                  </span>
                </div>
              </template>
              <span v-else class="text-sm text-muted-foreground">{{ t('usage.quota.none') }}</span>
            </div>
          </li>
        </ul>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
