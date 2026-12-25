<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The view Results of the Activity page: it reads the statistics and splits them.
const props = defineProps<{
  range: ActivityRange | null
  report: RunReportQuery
  now: Date
}>()

const { t } = useI18n()

const splitParam = useQueryParam('split')
const split = computed(() => statisticsGroup(splitParam.value))
const setSplit = (value: string) => (splitParam.value = value === 'step' ? null : value)
// A new minute moves the range, and a new range reads the statistics again.
const statistics = useRunStatisticsQuery(
  () => ({ ...props.report, group: split.value }),
  () => props.range !== null,
)
const results = computed(() => statistics.data.value)

const status = computed<ViewStatus>(() => {
  if (!props.range || results.value) return 'content'
  return statistics.status.value === 'error' ? 'error' : 'loading'
})
</script>

<template>
  <ViewFrame
    :title="t('nav.activity')"
    :status="status"
    shape="charts"
    :error="statistics.error.value"
    :empty-title="t('activity.empty.title')"
    :empty-text="t('activity.empty.text')"
    @retry="statistics.refetch()"
  >
    <template #intro>
      <p>{{ t('activity.results.text') }}</p>
      <p>{{ t('usage.estimateNote') }}</p>
    </template>
    <template #filters>
      <slot name="filters" />
    </template>

    <UiAlert v-if="!range" variant="destructive" role="alert">
      <UiAlertDescription>{{ t('activity.invalidRange') }}</UiAlertDescription>
    </UiAlert>
    <template v-else-if="results">
      <div role="group" :aria-label="t('activity.live.split')" class="flex flex-wrap items-center gap-2">
        <span class="text-sm text-muted-foreground" aria-hidden="true">{{ t('activity.live.split') }}</span>
        <UiButton
          v-for="value in statisticsGroups"
          :key="value"
          size="sm"
          :variant="split === value ? 'default' : 'outline'"
          :aria-pressed="split === value"
          @click="setSplit(value)"
          >{{ t(`activity.results.by.${value}`) }}</UiButton
        >
      </div>
      <ActivityResults :results="results" :filtered="!!(report.account || report.runner)" />
    </template>
  </ViewFrame>
</template>
