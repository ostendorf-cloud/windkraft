<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
defineProps<{ run: Schemas['Run']; provider: string }>()
const { t } = useI18n()
const format = useFormat()
const amount = (n: number) => (n === 0 ? t('limits.off') : format.number(n))
</script>
<template>
  <div v-if="run.run_stop_tokens != null" class="flex flex-col gap-1 wrap-anywhere text-sm" role="status">
    <strong v-if="run.stopped_by_token_limit">{{ t('limits.stopped') }}</strong>
    <strong v-else-if="run.stop_reached">{{ t('limits.completed') }}</strong>
    <strong v-else-if="run.warning_reached">{{ t('limits.warning') }}</strong>
    <span v-if="run.weighted_tokens != null">{{
      t('limits.used', { used: format.number(run.weighted_tokens) })
    }}</span>
    <span v-else-if="run.warning_tokens_used != null">{{
      t('limits.crossed', { used: format.number(run.warning_tokens_used) })
    }}</span>
    <span v-if="run.run_warning_tokens != null">{{
      t('limits.thresholds', { warn: amount(run.run_warning_tokens), stop: amount(run.run_stop_tokens) })
    }}</span>
    <span v-if="provider === 'codex'">{{ t('limits.codex') }}</span>
    <span v-if="run.token_check === 'unavailable'">{{ t('limits.unavailable') }}</span>
    <span v-else-if="run.token_check === 'live'">{{ t('limits.live') }}</span>
    <span v-else-if="provider !== 'codex'">{{ t('limits.late') }}</span>
    <span>{{ t('limits.weight') }}</span>
  </div>
</template>
