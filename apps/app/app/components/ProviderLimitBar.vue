<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One limit of an account: its window, a bar with the share that is left, and when it resets. A limit the
// program did not show says why. Nothing is guessed.
const props = defineProps<{
  limit: Schemas['ProviderLimit']
  provider: Schemas['AgentType']
  reserve: number
  /** The short form of the overview: this name with the share that is left, the bar and one sentence. */
  name?: string
}>()
const { t } = useI18n()
const format = useFormat()
const paceText = usePaceText()
const now = useNow()

const window = computed(() => limitWindow(props.limit.window))
const windowName = computed(() =>
  window.value.key === 'model'
    ? t('providers.limit.model', { model: window.value.model })
    : t(`providers.limit.${window.value.key}`),
)
const counts = computed(() => limitCounts(props.limit, now.value))
const low = computed(() => props.limit.left_percent !== null && props.limit.left_percent <= props.reserve)
const resets = computed(() =>
  props.limit.resets_at ? format.duration(secondsUntil(props.limit.resets_at, now.value)) : null,
)
const outlook = computed(() => limitOutlook(props.limit, props.provider, now.value))
const colors = computed(() => (outlook.value.pace ? paceClasses[outlook.value.pace] : null))
const sentence = computed(() => paceText(outlook.value.forecast, outlook.value.length))
const shortSentence = computed(() => paceText(outlook.value.forecast, outlook.value.length, { short: true }))
</script>

<template>
  <div v-if="name !== undefined">
    <p class="mb-1.5 flex items-baseline justify-between gap-2 text-sm">
      <span class="min-w-0 wrap-anywhere">{{ name }}</span>
      <span class="shrink-0 font-semibold tabular-nums">{{
        counts && limit.left_percent !== null
          ? format.percent(limit.left_percent)
          : t('providers.limit.unknown')
      }}</span>
    </p>
    <UiProgress
      v-if="counts && limit.left_percent !== null"
      :model-value="limit.left_percent"
      :aria-label="t('providers.limit.barLabel', { window: windowName, percent: limit.left_percent })"
      class="h-1.5 *:rounded-full"
      :class="[colors?.bar, 'bg-muted']"
    />
    <p class="mt-1 text-[12.5px] text-muted-foreground empty:hidden">
      <template v-if="counts && limit.left_percent !== null">{{ shortSentence }}</template>
      <template v-else>{{
        t(`providers.limit.unavailable.${limit.unavailable ?? 'not_reported'}`)
      }}</template>
    </p>
  </div>
  <div
    v-else
    class="grid grid-cols-[6rem_1fr] items-center gap-x-3 gap-y-1 text-sm sm:grid-cols-[7rem_10rem_1fr]"
  >
    <span class="font-medium">{{ windowName }}</span>
    <template v-if="counts && limit.left_percent !== null">
      <UiProgress
        :model-value="limit.left_percent"
        :aria-label="t('providers.limit.barLabel', { window: windowName, percent: limit.left_percent })"
        :class="colors?.bar"
      />
      <span class="col-span-2 tabular-nums sm:col-span-1">
        <span :class="colors?.text">{{
          t('providers.limit.left', { percent: format.percent(limit.left_percent) })
        }}</span>
        <template v-if="resets"> · {{ t('providers.limit.resets', { time: resets }) }}</template>
        <template v-if="low">
          ·
          <span class="font-medium">{{
            t('providers.limit.belowReserve', { percent: format.percent(reserve) })
          }}</span>
        </template>
      </span>
      <span v-if="sentence" class="col-span-2 sm:col-start-2" :class="colors?.text">{{ sentence }}</span>
    </template>
    <span v-else class="col-span-1 text-muted-foreground sm:col-span-2">
      {{ t(`providers.limit.unavailable.${limit.unavailable ?? 'not_reported'}`) }}
    </span>
  </div>
</template>
