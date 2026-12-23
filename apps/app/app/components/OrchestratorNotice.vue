<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

// Says that the orchestrator does not react: why, since when and what to do.
const props = defineProps<{ link?: boolean }>()
const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()
const orchestrator = useOrchestratorQuery()
const state = computed(() => orchestrator.data.value?.not_reacting ?? null)
</script>

<template>
  <UiAlert v-if="state" variant="destructive" role="status" data-testid="orchestrator-not-reacting">
    <CircleAlert />
    <UiAlertTitle class="line-clamp-none">{{
      state.cause === 'daily_limit'
        ? t('orchestrator.notReacting.limitTitle')
        : t('orchestrator.notReacting.title')
    }}</UiAlertTitle>
    <UiAlertDescription>
      <p>{{ t(`orchestrator.notReacting.${state.cause}`, { time: format.dateTime(state.since) }) }}</p>
      <NuxtLink v-if="props.link" :to="localePath('/orchestrator')" class="underline underline-offset-4">{{
        t('orchestrator.notReacting.link')
      }}</NuxtLink>
    </UiAlertDescription>
  </UiAlert>
</template>
