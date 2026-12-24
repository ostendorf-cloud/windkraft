<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

defineProps<{ state: Schemas['UsageReviewState'] }>()
const { t } = useI18n()
</script>

<template>
  <UiBadge :variant="state === 'failed' ? 'destructive' : 'outline'">
    {{ t(`usageReview.state.${state}`) }}
  </UiBadge>
</template>
