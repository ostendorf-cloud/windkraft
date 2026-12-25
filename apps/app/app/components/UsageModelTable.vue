<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// One row per model: a bar, the share of all tokens, the tokens and the estimated cost, at first sorted by share and
// colored by model family. A model with no name is "Unknown model", a model the server has no family for gets the
// neutral color.
const props = defineProps<{
  models: UsageLine[]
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
      shareBars(props.models.map((m) => ({ key: m.key, value: m.tokens }))).bars.map((b) => [b.key, b.width]),
    ),
)
const rows = computed(() =>
  sortLines(props.models, sort.value).map((model) => ({
    model,
    width: widths.value.get(model.key) ?? 0,
    name: model.empty ? t('usage.unknownModel') : model.label,
    familyName: model.familyUnknown ? t('usage.unknownProvider') : t(`usage.family.${model.family}`),
  })),
)
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-models">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.models.title') }}</h2>
      <UiCardDescription>{{ t('usage.models.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <ViewState :status="status" :error="error" shape="chart" @retry="emit('retry')">
        <p v-if="rows.length === 0" class="text-sm text-muted-foreground" role="status">
          {{ t('usage.empty.range') }}
        </p>
        <div v-else>
          <UiTable>
            <UiTableCaption>{{ t('usage.models.caption') }}</UiTableCaption>
            <UiTableHeader>
              <UiTableRow>
                <UiTableHead>{{ t('usage.column.model') }}</UiTableHead>
                <UiTableHead class="min-w-24"
                  ><span class="sr-only">{{ t('usage.column.bar') }}</span></UiTableHead
                >
                <UiTableHead class="text-right">{{ t('usage.column.share') }}</UiTableHead>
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
                  column="cost"
                  :label="t('usage.column.cost')"
                  :sort="sort"
                  @sort="sort = nextSort(sort, $event)"
                />
              </UiTableRow>
            </UiTableHeader>
            <UiTableBody>
              <UiTableRow v-for="row in rows" :key="row.model.key" data-testid="usage-model-row">
                <UiTableCell class="whitespace-normal">
                  <span class="block min-w-0 font-medium wrap-anywhere">{{ row.name }}</span>
                  <span class="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <span
                      class="inline-block size-2 rounded-full"
                      :style="{ backgroundColor: familyColor(row.model.family) }"
                      aria-hidden="true"
                    />
                    {{ row.familyName }}
                  </span>
                </UiTableCell>
                <UiTableCell
                  ><UsageBar :width="row.width" :color="familyColor(row.model.family)"
                /></UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{ format.share(row.model.share) }}</UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{
                  format.number(row.model.tokens)
                }}</UiTableCell>
                <UiTableCell class="text-right tabular-nums">{{
                  row.model.cacheShare === null ? t('usage.noValue') : format.ratio(row.model.cacheShare)
                }}</UiTableCell>
                <UiTableCell class="text-right tabular-nums">
                  {{ format.cost(row.model.cost) }}
                  <span
                    v-if="costIsEstimated(row.model.sums)"
                    class="block text-xs whitespace-normal text-muted-foreground"
                    >{{ t('usage.estimated') }}</span
                  >
                </UiTableCell>
              </UiTableRow>
            </UiTableBody>
          </UiTable>
        </div>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
