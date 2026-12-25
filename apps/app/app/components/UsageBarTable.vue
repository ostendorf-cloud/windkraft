<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Runs, tokens and cache share per row as horizontal bars: the steps, projects, accounts or tasks. A project
// row also has the merged pull requests and the tokens of one merge and of one
// changed line, an account row the cost.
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
  /** Shows the estimated cost. */
  costs?: boolean
  /** Makes the name of a row a link, for a row with a key. */
  link?: (key: string) => string
  /** A line below the table, empty for none. */
  note?: string
  status: ViewStatus
  error?: unknown
}>()
const emit = defineEmits<{ retry: [] }>()

const { t } = useI18n()
const format = useFormat()

const sort = ref(defaultLineSort)
const widths = computed(
  () =>
    new Map(
      shareBars(props.lines.map((l) => ({ key: l.key, value: l.tokens }))).bars.map((b) => [b.key, b.width]),
    ),
)
const rows = computed(() =>
  sortLines(props.lines, sort.value).map((line) => ({
    line,
    width: widths.value.get(line.key) ?? 0,
    name: line.external ? t('usage.externalSession') : line.empty ? props.emptyName : line.label,
    perMerge: line.merged ? Math.round(line.tokens / line.merged) : null,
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
                <SortHead
                  column="tokens"
                  :label="t('usage.column.tokens')"
                  :sort="sort"
                  @sort="sort = nextSort(sort, $event)"
                />
                <SortHead
                  column="cacheShare"
                  :label="t('usage.column.cacheShare')"
                  :sort="sort"
                  @sort="sort = nextSort(sort, $event)"
                />
                <SortHead
                  v-if="costs"
                  column="cost"
                  :label="t('usage.column.cost')"
                  :sort="sort"
                  @sort="sort = nextSort(sort, $event)"
                />
                <UiTableHead v-if="merges" class="text-right">{{ t('usage.column.merged') }}</UiTableHead>
                <UiTableHead v-if="merges" class="text-right">{{ t('usage.column.yield') }}</UiTableHead>
                <UiTableHead v-if="merges" class="text-right">{{ t('usage.column.lineYield') }}</UiTableHead>
              </UiTableRow>
            </UiTableHeader>
            <UiTableBody>
              <UiTableRow v-for="row in rows" :key="row.line.key" data-testid="usage-line">
                <UiTableCell class="min-w-32 font-medium whitespace-normal wrap-anywhere">
                  <NuxtLink
                    v-if="link && !row.line.empty && !row.line.external"
                    :to="link(row.line.key)"
                    class="underline underline-offset-4"
                    >{{ row.name }}</NuxtLink
                  >
                  <template v-else>{{ row.name }}</template>
                </UiTableCell>
                <UiTableCell><UsageBar :width="row.width" color="var(--usage-input)" /></UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{ format.number(row.line.runs) }}</UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{
                  format.number(row.line.tokens)
                }}</UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{
                  row.line.cacheShare === null ? t('usage.noValue') : format.ratio(row.line.cacheShare)
                }}</UiTableCell>
                <UiTableCell v-if="costs" class="text-right tabular-nums">
                  {{ format.cost(row.line.cost) }}
                  <span
                    v-if="costIsEstimated(row.line.sums)"
                    class="block text-xs whitespace-normal text-muted-foreground"
                    >{{ t('usage.estimated') }}</span
                  >
                </UiTableCell>
                <UiTableCell v-if="merges" class="text-right tabular-nums">{{
                  format.number(row.line.merged ?? 0)
                }}</UiTableCell>
                <UiTableCell v-if="merges" class="text-right tabular-nums">
                  {{ row.perMerge === null ? t('usage.noValue') : format.number(row.perMerge) }}
                </UiTableCell>
                <UiTableCell v-if="merges" class="text-right tabular-nums">
                  {{ row.lineTokens === null ? t('usage.noValue') : format.number(row.lineTokens) }}
                </UiTableCell>
              </UiTableRow>
            </UiTableBody>
          </UiTable>
          <p v-if="note" class="pt-2 text-sm text-muted-foreground">{{ note }}</p>
        </div>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
