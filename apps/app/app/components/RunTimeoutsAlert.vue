<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import { TimerOff } from '@lucide/vue'

// The runs that hit the time limit of their step stand out: a count, an icon and a link to each.
defineProps<{
  total: number
  runs: Schemas['TimedOutRun'][]
}>()

const { t, locale } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

function work(run: Schemas['TimedOutRun']): string {
  if (run.step_key === '@chat') return t('activity.chat')
  if (run.step_key === '@sort') return t('activity.sorting')
  if (run.step_key === '@orchestrator') return t('orchestrator.name')
  if (run.step_key === '@opinion') return t('activity.opinions')
  if (run.step_key === '@usage_review') return t('activity.usageReviews')
  return run.step_name
}
</script>

<template>
  <UiAlert variant="destructive" role="alert" data-testid="activity-timeouts">
    <TimerOff />
    <UiAlertTitle class="line-clamp-none">{{
      t('activity.timeouts.title', { count: total }, total)
    }}</UiAlertTitle>
    <UiAlertDescription class="min-w-0">
      <p v-if="total > runs.length">{{ t('activity.timeouts.newest', { count: runs.length }) }}</p>
      <ul class="flex w-full min-w-0 flex-col gap-1">
        <li v-for="run in runs" :key="run.run_id" class="min-w-0 [overflow-wrap:anywhere]">
          <NuxtLink
            :to="localePath(`/sessions/${run.session_id}`)"
            class="font-medium underline underline-offset-2"
          >
            <template v-if="run.task_number !== null">#{{ run.task_number }} {{ run.task_title }}</template>
            <template v-else>{{ work(run) }}</template>
          </NuxtLink>
          <span>
            · {{ work(run) }} · {{ run.runner_name }} · {{ utcTime(locale, run.ended_at) }} ·
            {{ t('activity.timeouts.ran', { duration: format.duration(run.run_seconds) }) }}
          </span>
        </li>
      </ul>
    </UiAlertDescription>
  </UiAlert>
</template>
