<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The estimated cost split into the kinds of tokens, as the server splits it. What it cannot split has a
// row of its own when there is some.
const props = defineProps<{ sums: Schemas['UsageSums'] }>()

const { t } = useI18n()
const format = useFormat()

const rows = computed(() => {
  const kinds = props.sums.cost_by_kind
  if (!kinds) return []
  const parts = [
    { key: 'input', part: kinds.input },
    { key: 'output', part: kinds.output },
    { key: 'cacheRead', part: kinds.cache_read },
    { key: 'cacheWrite', part: kinds.cache_write },
  ].map(({ key, part }) => ({
    name: t(`usage.tokens.${key}`),
    color: tokenSeries.find((s) => s.key === key)!.color as string,
    part,
  }))
  if (kinds.not_split.cost_usd > 0)
    parts.push({ name: t('usage.costKinds.notSplit'), color: familyColor('unknown'), part: kinds.not_split })
  return parts
})
</script>

<template>
  <UiCard class="min-w-0" data-testid="usage-cost-kinds">
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('usage.costKinds.title') }}</h2>
      <UiCardDescription>{{ t('usage.costKinds.text') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <p v-if="rows.length === 0" class="text-sm text-muted-foreground" role="status">
        {{ t('usage.costKinds.none') }}
      </p>
      <ul v-else class="flex flex-col gap-3 text-sm">
        <li v-for="row in rows" :key="row.name" class="flex flex-col gap-1">
          <span class="flex flex-wrap items-center justify-between gap-x-4">
            <span class="flex items-center gap-2 font-medium">
              <span
                class="inline-block size-3 rounded-sm"
                :style="{ backgroundColor: row.color }"
                aria-hidden="true"
              />
              {{ row.name }}
            </span>
            <span class="tabular-nums">
              {{ format.cost(row.part.cost_usd) }}
              <template v-if="row.part.share !== null"> · {{ format.ratio(row.part.share) }}</template>
            </span>
          </span>
          <UsageBar :width="(row.part.share ?? 0) * 100" :color="row.color" />
        </li>
      </ul>
    </UiCardContent>
  </UiCard>
</template>
