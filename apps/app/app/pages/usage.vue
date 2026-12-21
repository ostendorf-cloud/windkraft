<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const format = useFormat()
useHead({ title: () => t('nav.usage') })

// The range and the group live in the URL, so that a reload and a shared link show the same report.
const defaults = lastDays(new Date())
const fromParam = useQueryParam('from')
const toParam = useQueryParam('to')
const groupParam = useQueryParam('group')

const from = computed({
  get: () => fromParam.value ?? defaults.from,
  set: (value: string) => {
    fromParam.value = value === defaults.from ? null : value
  },
})
const to = computed({
  get: () => toParam.value ?? defaults.to,
  set: (value: string) => {
    toParam.value = value === defaults.to ? null : value
  },
})
const group = computed<UsageGroup>({
  get: () => usageGroups.find((g) => g === groupParam.value) ?? '',
  set: (value) => {
    groupParam.value = value || null
  },
})

const valid = computed(() => rangeIsValid(from.value, to.value))
const query = useUsageQuery(() => ({ from: from.value, to: to.value, group: group.value }))
const report = computed(() => (valid.value ? query.data.value : undefined))
const lines = computed(() => (report.value ? usageLines(report.value) : []))
const totalsPartial = computed(() => (report.value ? costIsPartial(report.value.totals) : false))

const groupOptions = computed(() => [
  { value: '', label: t('usage.group.none') },
  { value: 'project', label: t('usage.group.project') },
  { value: 'account', label: t('usage.group.account') },
  { value: 'model', label: t('usage.group.model') },
  { value: 'task', label: t('usage.group.task') },
  { value: 'step', label: t('usage.group.step') },
  { value: 'provider', label: t('usage.group.provider') },
])

const status = computed<ViewStatus>(() => {
  if (!valid.value) return 'content'
  if (query.status.value === 'pending') return 'loading'
  if (query.status.value === 'error' && !query.data.value) return 'error'
  return 'content'
})

const keyHeader = computed(() => (group.value ? t(`usage.group.${group.value}`) : ''))

function cost(sums: { cost_usd: number }, partial: boolean): string {
  return partial
    ? t('usage.approxPartial', { cost: format.cost(sums.cost_usd) })
    : t('usage.approx', { cost: format.cost(sums.cost_usd) })
}
</script>

<template>
  <ViewFrame
    :title="t('nav.usage')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('usage.empty.title')"
    :empty-text="t('usage.empty.text')"
    @retry="query.refetch()"
  >
    <template #filters>
      <TextField v-model="from" type="date" :label="t('usage.from')" />
      <TextField v-model="to" type="date" :label="t('usage.to')" />
      <FilterSelect v-model="group" :label="t('usage.groupBy')" :options="groupOptions" />
    </template>

    <p class="max-w-3xl text-sm text-muted-foreground">{{ t('usage.text') }}</p>

    <UiAlert v-if="!valid" variant="destructive" role="alert">
      <UiAlertDescription>{{ t('usage.invalidRange') }}</UiAlertDescription>
    </UiAlert>

    <template v-else-if="report">
      <p v-if="lines.length === 0" class="text-sm text-muted-foreground" role="status">
        {{ t('usage.empty.range') }}
      </p>
      <UiTable v-else data-testid="usage-table">
        <UiTableCaption>{{ t('usage.caption') }}</UiTableCaption>
        <UiTableHeader>
          <UiTableRow>
            <UiTableHead>{{ t('usage.column.day') }}</UiTableHead>
            <UiTableHead v-if="group">{{ keyHeader }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('usage.column.runs') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('usage.column.runTime') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('usage.column.requests') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('usage.column.input') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('usage.column.output') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('usage.column.cacheRead') }}</UiTableHead>
            <UiTableHead class="text-right">{{ t('usage.column.cacheWrite') }}</UiTableHead>
            <UiTableHead class="min-w-40 text-right">{{ t('usage.column.cost') }}</UiTableHead>
          </UiTableRow>
        </UiTableHeader>
        <UiTableBody>
          <UiTableRow v-for="line in lines" :key="line.id">
            <UiTableCell class="tabular-nums">{{ line.day }}</UiTableCell>
            <UiTableCell v-if="group">{{ line.label }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{ format.number(line.sums.runs) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.duration(line.sums.run_seconds)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{ format.number(line.sums.requests) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(line.sums.input_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(line.sums.output_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(line.sums.cache_read_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(line.sums.cache_creation_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">
              <span>{{ cost(line.sums, line.partial) }}</span>
              <!-- The bar is the cost against the largest line. The number beside it says the same. -->
              <span class="mt-1 block h-1.5 rounded-full bg-muted" aria-hidden="true">
                <span class="block h-full rounded-full bg-primary" :style="{ width: `${line.share}%` }" />
              </span>
            </UiTableCell>
          </UiTableRow>
        </UiTableBody>
        <UiTableFooter>
          <UiTableRow>
            <UiTableCell :colspan="group ? 2 : 1" class="font-semibold">{{ t('usage.totals') }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{ format.number(report.totals.runs) }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.duration(report.totals.run_seconds)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(report.totals.requests)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(report.totals.input_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(report.totals.output_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(report.totals.cache_read_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              format.number(report.totals.cache_creation_tokens)
            }}</UiTableCell>
            <UiTableCell class="text-right tabular-nums">{{
              cost(report.totals, totalsPartial)
            }}</UiTableCell>
          </UiTableRow>
        </UiTableFooter>
      </UiTable>
      <p class="max-w-3xl text-sm text-muted-foreground">{{ t('usage.estimate') }}</p>
    </template>
  </ViewFrame>
</template>
