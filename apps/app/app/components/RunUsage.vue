<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const props = defineProps<{ usage: Schemas['RunUsage'] | null | undefined }>()

const { t } = useI18n()
const format = useFormat()
const view = computed(() => runUsageView(props.usage))

const share = computed(() => {
  const value = view.value?.cacheShare ?? null
  return value === null ? '' : t('session.usage.share', { share: format.ratio(value) })
})
const summary = computed(() => {
  if (!view.value) return ''
  const text = t('session.usage.summary', {
    cost: format.cost(view.value.costUsd),
    input: format.number(view.value.inputTokens),
    output: format.number(view.value.outputTokens),
    cache: format.number(view.value.cacheTokens),
  })
  return share.value ? `${text} · ${share.value}` : text
})

// The tooltip holds all four numbers, the requests, the models and the note about the estimate.
const details = computed(() => {
  const v = view.value
  if (!v) return ''
  const parts = [
    t('session.usage.details', {
      input: format.number(v.inputTokens),
      output: format.number(v.outputTokens),
      cacheRead: format.number(v.cacheReadTokens),
      cacheCreation: format.number(v.cacheCreationTokens),
      requests: format.number(v.requests),
      models: v.models.length > 0 ? v.models.join(', ') : t('session.usage.noModels'),
    }),
  ]
  if (share.value) parts.push(t('session.usage.shareDetail', { share: format.ratio(v.cacheShare!) }))
  if (v.incomplete) {
    parts.push(
      t('session.usage.incompleteDetail', {
        costed: format.number(v.costedRequests),
        requests: format.number(v.requests),
      }),
    )
  }
  // The text of the agent stays for the costs it reported itself.
  if (v.estimatedRequests > 0) parts.push(t('session.usage.estimateByWindkraft'))
  if (v.estimatedRequests === 0 || v.costedRequests > v.estimatedRequests)
    parts.push(t('session.usage.estimate'))
  return parts.join(' ')
})
</script>

<template>
  <span v-if="view" :title="details" data-testid="run-usage">
    {{ summary }}<template v-if="view.incomplete"> ({{ t('session.usage.incomplete') }})</template
    ><template v-if="view.estimatedRequests > 0"> ({{ t('usage.estimated') }})</template>
  </span>
</template>
