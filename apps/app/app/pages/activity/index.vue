<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import ActivityHoldUps from '~/components/ActivityHoldUps.vue'
import ActivityOrchestrator from '~/components/ActivityOrchestrator.vue'
import ActivityResultsView from '~/components/ActivityResultsView.vue'
import ActivityRuns from '~/components/ActivityRuns.vue'

const { t } = useI18n()
const localePath = useLocalePath()
useHead({ title: () => t('nav.activity') })

// The view, the range and the filters live in the URL, so that a reload and a shared link show the same page.
const viewParam = useQueryParam('view')
const view = computed(() => activityView(viewParam.value))
const setView = (value: ActivityView) => (viewParam.value = value === 'runs' ? null : value)
// Each view is one `ViewFrame`, so its `back` falls through to that.
const components = {
  runs: ActivityRuns,
  results: ActivityResultsView,
  'hold-ups': ActivityHoldUps,
  orchestrator: ActivityOrchestrator,
}

const filters = useActivityFilters()
const { now, range, report } = filters

// A live run grows without an event, so the page moves on and reads the reports again every minute.
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => (now.value = new Date()), 60_000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <component
    :is="components[view]"
    :range="range"
    :report="report"
    :now="now"
    :back="{ to: localePath('/'), label: t('nav.overview') }"
  >
    <template #filters>
      <ActivityFilters :filters="filters" />
      <div role="group" :aria-label="t('activity.viewLabel')" class="flex w-full flex-wrap gap-2">
        <UiButton
          v-for="value in activityViews"
          :key="value"
          size="sm"
          :variant="view === value ? 'default' : 'outline'"
          :aria-pressed="view === value"
          @click="setView(value)"
          >{{ t(`activity.view.${value}`) }}</UiButton
        >
      </div>
    </template>
  </component>
</template>
