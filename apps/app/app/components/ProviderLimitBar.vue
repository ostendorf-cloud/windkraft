<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One limit of an account: its window, a bar with the share that is left, and when it resets. A limit the
// program did not show says why. Nothing is guessed.
const props = defineProps<{ limit: Schemas['ProviderLimit']; reserve: number }>()
const { t } = useI18n()
const format = useFormat()

const window = computed(() => limitWindow(props.limit.window))
const name = computed(() =>
  window.value.key === 'model'
    ? t('providers.limit.model', { model: window.value.model })
    : t(`providers.limit.${window.value.key}`),
)
const counts = computed(() => limitCounts(props.limit))
const low = computed(() => props.limit.left_percent !== null && props.limit.left_percent <= props.reserve)
const resets = computed(() =>
  props.limit.resets_at ? format.duration(secondsUntil(props.limit.resets_at)) : null,
)
</script>

<template>
  <div class="grid grid-cols-[6rem_1fr] items-center gap-x-3 gap-y-1 text-sm sm:grid-cols-[7rem_10rem_1fr]">
    <span class="font-medium">{{ name }}</span>
    <template v-if="counts && limit.left_percent !== null">
      <UiProgress
        :model-value="limit.left_percent"
        :aria-label="t('providers.limit.barLabel', { window: name, percent: limit.left_percent })"
        :class="low ? 'bg-destructive/20 [&>div]:bg-destructive' : ''"
      />
      <span class="col-span-2 tabular-nums sm:col-span-1">
        {{ t('providers.limit.left', { percent: format.percent(limit.left_percent) }) }}
        <template v-if="resets"> · {{ t('providers.limit.resets', { time: resets }) }}</template>
        <template v-if="low">
          · {{ t('providers.limit.belowReserve', { percent: format.percent(reserve) }) }}</template
        >
      </span>
    </template>
    <span v-else class="col-span-1 text-muted-foreground sm:col-span-2">
      {{ t(`providers.limit.unavailable.${limit.unavailable ?? 'not_reported'}`) }}
    </span>
  </div>
</template>
