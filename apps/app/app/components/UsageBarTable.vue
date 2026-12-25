<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Runs and tokens per row as horizontal bars: the steps or the projects. A project row also has the merged
// pull requests, the tokens of one merge and the tokens of one changed line.
const props = defineProps<{
  title: string
  text: string
  caption: string
  nameHeader: string
  lines: UsageLine[]
  /** The empty key shows as this text. */
  emptyName: string
  /** Shows the merged pull requests and the yield. */
  merges?: boolean
  status: ViewStatus
  error?: unknown
}>()
const emit = defineEmits<{ retry: [] }>()

const { t } = useI18n()
const format = useFormat()

const bars = computed(() => shareBars(props.lines.map((l) => ({ key: l.key, value: l.tokens }))).bars)
const rows = computed(() =>
  props.lines.map((line, i) => ({
    line,
    width: bars.value[i]?.width ?? 0,
    name: line.empty ? props.emptyName : line.label,
    yieldTokens: line.merged === null ? null : yieldPerMerge(line.tokens, line.merged),
    lineTokens: line.changes === null ? null : yieldPerLine(line.changes.tokens, changedLines(line.changes)),
  })),
)
</script>

<template>
  <UiCard class="min-w-0">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ title }}</h2>
      <UiCardDescription>{{ text }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <ViewState :status="status" :error="error" shape="chart" @retry="emit('retry')">
        <p v-if="rows.length === 0" class="text-sm text-muted-foreground" role="status">
          {{ t('usage.empty.range') }}
        </p>
        <div v-else>
          <UiTable>
            <UiTableCaption>{{ caption }}</UiTableCaption>
            <UiTableHeader>
              <UiTableRow>
                <UiTableHead>{{ nameHeader }}</UiTableHead>
                <UiTableHead class="min-w-24"
                  ><span class="sr-only">{{ t('usage.column.bar') }}</span></UiTableHead
                >
                <UiTableHead class="text-right">{{ t('usage.column.runs') }}</UiTableHead>
                <UiTableHead class="text-right">{{ t('usage.column.tokens') }}</UiTableHead>
                <UiTableHead v-if="merges" class="text-right">{{ t('usage.column.merged') }}</UiTableHead>
                <UiTableHead v-if="merges" class="text-right">{{ t('usage.column.yield') }}</UiTableHead>
                <UiTableHead v-if="merges" class="text-right">{{ t('usage.column.lineYield') }}</UiTableHead>
              </UiTableRow>
            </UiTableHeader>
            <UiTableBody>
              <UiTableRow v-for="row in rows" :key="row.line.key">
                <UiTableCell class="font-medium whitespace-normal wrap-anywhere">{{ row.name }}</UiTableCell>
                <UiTableCell><UsageBar :width="row.width" color="var(--usage-input)" /></UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{ format.number(row.line.runs) }}</UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{
                  format.number(row.line.tokens)
                }}</UiTableCell>
                <UiTableCell v-if="merges" class="text-right tabular-nums">{{
                  format.number(row.line.merged ?? 0)
                }}</UiTableCell>
                <UiTableCell v-if="merges" class="text-right tabular-nums">
                  {{ row.yieldTokens === null ? t('usage.noValue') : format.number(row.yieldTokens) }}
                </UiTableCell>
                <UiTableCell v-if="merges" class="text-right tabular-nums">
                  {{ row.lineTokens === null ? t('usage.noValue') : format.number(row.lineTokens) }}
                </UiTableCell>
              </UiTableRow>
            </UiTableBody>
          </UiTable>
        </div>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
