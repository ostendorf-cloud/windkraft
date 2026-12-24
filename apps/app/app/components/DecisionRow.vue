<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import type { RouteLocationRaw } from 'vue-router'

// One decision record in its short form. The row is a link to the record.
defineProps<{ decision: Schemas['Decision']; to: RouteLocationRaw }>()
const { t, locale } = useI18n()
</script>

<template>
  <UiItem as-child variant="outline" size="sm">
    <NuxtLink :to="to">
      <UiItemContent class="min-w-0 basis-48">
        <UiItemTitle class="w-full min-w-0 items-start">
          <span class="shrink-0 text-muted-foreground tabular-nums">{{
            decisionNumber(decision.number)
          }}</span>
          <span class="min-w-0 wrap-anywhere">{{ decision.title }}</span>
        </UiItemTitle>
        <UiItemDescription v-if="decision.summary" class="wrap-anywhere">
          {{ decision.summary }}
        </UiItemDescription>
      </UiItemContent>
      <UiItemActions class="max-w-full min-w-0 flex-wrap justify-end">
        <span v-if="decision.date" class="text-sm text-muted-foreground">
          {{ formatDay(decision.date, locale) }}
        </span>
        <UiBadge v-if="decision.scope === 'global'" variant="secondary">
          {{ t('decisions.scopeName.global') }}
        </UiBadge>
        <span v-else class="min-w-0 text-sm wrap-anywhere text-muted-foreground">
          {{ repositoryName(decision.repository_url) }}
        </span>
        <UiBadge :variant="decision.status === 'accepted' ? 'default' : 'outline'">
          {{ t(`decisions.status.${decision.status}`) }}
        </UiBadge>
      </UiItemActions>
    </NuxtLink>
  </UiItem>
</template>
