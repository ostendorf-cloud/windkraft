<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One program as a button: its logo and the limit that counts, with a popover that names every account and
// limit. The row at the top and the header of a phone both show it.
defineOptions({ inheritAttrs: false })
const props = defineProps<{
  status: ProviderStatus
  now: number
  /** Shows a pause as one word. A screen reader still hears when it ends. */
  short?: boolean
}>()
const { t } = useI18n()
const format = useFormat()
const paceText = usePaceText()

const text = computed(() => {
  const status = props.status
  if (status.kind === 'paused') return t('statusLine.paused', { time: format.dateTime(status.until) })
  if (status.kind === 'unavailable') return t('statusLine.unavailable')
  const left = format.percent(status.leftPercent ?? 0)
  return status.until
    ? t('statusLine.limit', { percent: left, time: format.duration(secondsUntil(status.until, props.now)) })
    : left
})
function limitName(window: string): string {
  const parsed = limitWindow(window)
  return t(`providers.limit.${parsed.key}`, { model: parsed.model })
}

const textColor = computed(() => {
  const status = props.status
  if (status.kind === 'paused') return 'text-destructive'
  if (status.kind === 'unavailable') return 'text-muted-foreground'
  return status.shown?.pace ? paceClasses[status.shown.pace].text : ''
})

function sentence(limit: Schemas['ProviderLimit'], provider: Schemas['AgentType']) {
  const { forecast, length, pace } = limitOutlook(limit, provider, props.now)
  return { text: paceText(forecast, length), color: pace ? paceClasses[pace].text : '' }
}

/** What a screen reader hears after the number: the account, the window and the sentence of the limit. */
const spoken = computed(() => {
  const { shown, provider } = props.status
  if (!shown) return ''
  const { account, limit } = shown
  return [account.name, limitName(limit.window), sentence(limit, provider).text]
    .filter((part) => part !== '')
    .join(', ')
})

// The popover names every limit with its own sentence.
const accounts = computed(() =>
  props.status.accounts.map((account) => ({
    ...account,
    limits: account.limits.map((limit) => ({ ...limit, pace: sentence(limit, props.status.provider) })),
  })),
)
</script>

<template>
  <UiPopover>
    <UiPopoverTrigger as-child>
      <button
        v-bind="$attrs"
        type="button"
        class="inline-flex min-h-6 items-center gap-1.5 rounded-md tabular-nums underline-offset-4 hover:underline"
      >
        <ProviderLogo :provider="status.provider" class="[--logo-size:1rem]" />
        <template v-if="short && status.kind === 'paused'">
          <span :class="textColor" aria-hidden="true">{{ t('statusLine.pausedShort') }}</span>
          <span class="sr-only">{{ text }}</span>
        </template>
        <span v-else :class="textColor">{{ text }}</span>
        <span v-if="spoken" class="sr-only">{{ spoken }}</span>
      </button>
    </UiPopoverTrigger>
    <UiPopoverContent class="w-80 text-sm">
      <p class="mb-2 font-medium">{{ t(`providers.name.${status.provider}`) }}</p>
      <p v-if="status.kind === 'unavailable'" class="mb-2 text-muted-foreground">
        {{ t(`providers.limit.unavailable.${status.reason ?? 'not_reported'}`) }}
      </p>
      <ul class="flex flex-col gap-2">
        <li v-for="account in accounts" :key="account.name">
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
</template>
