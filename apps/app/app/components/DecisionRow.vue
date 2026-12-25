<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import type { RouteLocationRaw } from 'vue-router'

// One decision record in its short form. The row is a link to the record.
defineProps<{ decision: Schemas['Decision']; to: RouteLocationRaw }>()
const { t, locale } = useI18n()
</script>

<template>
  <ListRow
    :title="decision.title"
    :number="decisionNumber(decision.number)"
    :line="[decision.summary]"
    clamp
    :time="decision.date ? formatDay(decision.date, locale) : undefined"
    :to="to"
  >
    <template #badges>
      <UiBadge v-if="decision.scope === 'global'" variant="secondary">
        {{ t('decisions.scopeName.global') }}
      </UiBadge>
      <span v-else class="min-w-0 text-sm wrap-anywhere text-muted-foreground">
        {{ repositoryName(decision.repository_url) }}
      </span>
      <UiBadge variant="outline">
        {{ t(`decisions.status.${decision.status}`) }}
      </UiBadge>
    </template>
  </ListRow>
</template>
