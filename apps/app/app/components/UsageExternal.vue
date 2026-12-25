<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The sessions outside windkraft by computer, account and model. They have no project, so a chosen
// project leaves them out.
const props = defineProps<{
  range: UsageRange
  account: string | null
  project: string | null
}>()

const { t } = useI18n()
const format = useFormat()
const settingsLink = useSettingsLink()

const usage = useExternalUsageQuery(
  () => ({ ...daysOfRange(props.range), account: props.account }),
  () => !props.project,
)
const status = useViewState(usage, () => (usage.data.value ? 1 : 0))
const rows = computed(() => usage.data.value?.rows ?? [])
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-external">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.external.title') }}</h2>
      <UiCardDescription>{{ t('usage.external.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <p v-if="project" class="text-sm text-muted-foreground" role="status">
        {{ t('usage.external.noProject') }}
      </p>
      <ViewState v-else :status="status" :error="usage.error.value" shape="rows" @retry="usage.refetch()">
        <div v-if="rows.length === 0" class="flex flex-col items-start gap-3">
          <p class="text-sm text-muted-foreground" role="status">{{ t('usage.external.empty') }}</p>
          <UiButton as-child variant="outline" size="sm">
            <NuxtLink :to="settingsLink('usage-reporters')">{{ t('usage.external.setUp') }}</NuxtLink>
          </UiButton>
        </div>
        <!-- The table is wider than the card: the keyboard has to reach it to scroll. -->
        <UiTable v-else tabindex="0" role="region" :aria-label="t('usage.external.caption')">
          <UiTableCaption>{{ t('usage.external.caption') }}</UiTableCaption>
          <UiTableHeader>
            <UiTableRow>
              <UiTableHead>{{ t('usage.external.name') }}</UiTableHead>
              <UiTableHead>{{ t('usage.column.account') }}</UiTableHead>
              <UiTableHead>{{ t('usage.column.model') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.external.sessions') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.external.input') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.external.output') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.external.cacheRead') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.external.cacheWrite') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.column.cacheShare') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.column.cost') }}</UiTableHead>
              <UiTableHead class="text-right">{{ t('usage.external.lastRequest') }}</UiTableHead>
            </UiTableRow>
          </UiTableHeader>
          <UiTableBody>
            <UiTableRow
              v-for="row in rows"
              :key="`${row.name}\n${row.account}\n${row.model}`"
              data-testid="usage-external-row"
            >
              <UiTableCell class="min-w-32 font-medium whitespace-normal wrap-anywhere">{{
                row.name
              }}</UiTableCell>
              <UiTableCell class="min-w-24 whitespace-normal wrap-anywhere">{{ row.account }}</UiTableCell>
              <UiTableCell class="min-w-32 whitespace-normal wrap-anywhere">{{ row.model }}</UiTableCell>
              <UiTableCell class="text-right tabular-nums">{{ format.number(row.sessions) }}</UiTableCell>
              <UiTableCell class="text-right tabular-nums">{{ format.number(row.input_tokens) }}</UiTableCell>
              <UiTableCell class="text-right tabular-nums">{{
                format.number(row.output_tokens)
              }}</UiTableCell>
              <UiTableCell class="text-right tabular-nums">{{
                format.number(row.cache_read_tokens)
              }}</UiTableCell>
              <UiTableCell class="text-right tabular-nums">{{
                format.number(row.cache_creation_tokens)
              }}</UiTableCell>
              <UiTableCell class="text-right tabular-nums">{{
                row.cache_share === null ? t('usage.noValue') : format.ratio(row.cache_share)
              }}</UiTableCell>
              <UiTableCell class="text-right tabular-nums">
                {{ row.costed_requests === 0 ? t('usage.noValue') : format.cost(row.cost_usd) }}
                <span
                  v-if="row.costed_requests > 0 && row.costed_requests < row.requests"
                  class="block text-xs whitespace-normal text-muted-foreground"
                  >{{ t('usage.external.incomplete') }}</span
                >
              </UiTableCell>
              <UiTableCell class="text-right tabular-nums">{{
                format.dateTime(row.last_request_at)
              }}</UiTableCell>
            </UiTableRow>
          </UiTableBody>
        </UiTable>
      </ViewState>
    </UiCardContent>
  </UiCard>
</template>
