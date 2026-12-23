<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The period, project, account and runner of the pages under Activity.
const props = defineProps<{ filters: ActivityFilters }>()

const { t } = useI18n()
const { preset, presetValue, from, to, projectValue, accountValue, runnerValue } = props.filters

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
</script>

<template>
  <FilterSelect v-model="presetValue" :label="t('activity.rangeLabel')" :options="presetOptions" />
  <template v-if="preset === 'custom'">
    <TextField v-model="from" type="date" :label="t('activity.from')" />
    <TextField v-model="to" type="date" :label="t('activity.to')" />
  </template>
  <FilterSelect v-model="projectValue" :label="t('activity.projectLabel')" :options="projectOptions" />
  <FilterSelect v-model="accountValue" :label="t('activity.accountLabel')" :options="accountOptions" />
  <FilterSelect v-model="runnerValue" :label="t('activity.runnerLabel')" :options="runnerOptions" />
</template>
