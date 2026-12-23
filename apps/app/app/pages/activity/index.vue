<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import ActivityHoldUps from '~/components/ActivityHoldUps.vue'
import ActivityRuns from '~/components/ActivityRuns.vue'

const { t } = useI18n()
useHead({ title: () => t('nav.activity') })

// The range, the filters and the split live in the URL, so that a reload and a shared link show the same page.
const now = ref(new Date())
const defaultDay = isoDay(now.value)
const rangeParam = useQueryParam('range')
const fromParam = useQueryParam('from')
const toParam = useQueryParam('to')
const projectParam = useQueryParam('project')
const accountParam = useQueryParam('account')
const runnerParam = useQueryParam('runner')
const viewParam = useQueryParam('view')
const view = computed<ActivityView>(() => (viewParam.value === 'hold-ups' ? 'hold-ups' : 'runs'))
const setView = (value: ActivityView) => (viewParam.value = value === 'runs' ? null : value)

const preset = computed<ActivityPreset>(() =>
  isActivityPreset(rangeParam.value) ? rangeParam.value : defaultActivityPreset,
)
const presetValue = computed({
  get: () => preset.value as string,
  set: (value: string) => {
    now.value = new Date()
    rangeParam.value = value === defaultActivityPreset ? null : value
  },
})
const from = computed({
  get: () => fromParam.value ?? defaultDay,
  set: (value: string) => (fromParam.value = value === defaultDay ? null : value),
})
const to = computed({
  get: () => toParam.value ?? defaultDay,
  set: (value: string) => (toParam.value = value === defaultDay ? null : value),
})
const projectValue = computed({
  get: () => projectParam.value ?? '',
  set: (value: string) => (projectParam.value = value || null),
})
const accountValue = computed({
  get: () => accountParam.value ?? '',
  set: (value: string) => (accountParam.value = value || null),
})
const runnerValue = computed({
  get: () => runnerParam.value ?? '',
  set: (value: string) => (runnerParam.value = value || null),
})
const range = computed<ActivityRange | null>(() =>
  preset.value === 'custom'
    ? activityRange({ from: from.value, to: to.value }, now.value)
    : activityRange({ preset: preset.value }, now.value),
)
const report = computed(() => ({
  ...(range.value ?? { from: '', to: '', bucket: '1h' as const }),
  project: projectParam.value,
  account: accountParam.value,
  runner: runnerParam.value,
}))

// A live run grows without an event, so the page moves on and reads the reports again every minute.
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => (now.value = new Date()), 60_000)
})
onUnmounted(() => clearInterval(timer))

const projects = useProjectListQuery(false)
const accounts = useProviderAccountsQuery()
const runners = useRunnerListQuery()

const presetOptions = computed(() =>
  activityPresets.map((value) => ({ value, label: t(`activity.range.${value}`) })),
)
const projectOptions = computed(() => [
  { value: '', label: t('activity.allProjects') },
  ...projects.items.value.map((p) => ({ value: p.id, label: p.name })),
])
const accountOptions = computed(() => [
  { value: '', label: t('activity.allAccounts') },
  ...(accounts.data.value?.items ?? []).map((a) => ({ value: a.name, label: a.name })),
])
const runnerOptions = computed(() => [
  { value: '', label: t('activity.allRunners') },
  ...runners.items.value.map((r) => ({ value: r.id, label: r.name })),
])

const views = ['runs', 'hold-ups'] as const satisfies readonly ActivityView[]
</script>

<template>
  <component
    :is="view === 'runs' ? ActivityRuns : ActivityHoldUps"
    :range="range"
    :report="report"
    :now="now"
  >
    <template #filters>
      <FilterSelect v-model="presetValue" :label="t('activity.rangeLabel')" :options="presetOptions" />
      <template v-if="preset === 'custom'">
        <TextField v-model="from" type="date" :label="t('activity.from')" />
        <TextField v-model="to" type="date" :label="t('activity.to')" />
      </template>
      <FilterSelect v-model="projectValue" :label="t('activity.projectLabel')" :options="projectOptions" />
      <FilterSelect v-model="accountValue" :label="t('activity.accountLabel')" :options="accountOptions" />
      <FilterSelect v-model="runnerValue" :label="t('activity.runnerLabel')" :options="runnerOptions" />
      <div role="group" :aria-label="t('activity.viewLabel')" class="flex w-full flex-wrap justify-end gap-2">
        <UiButton
          v-for="value in views"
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
