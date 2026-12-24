<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The folded line of a day: what the orchestrator did, counted from its log.
const props = defineProps<{ counts: ConversationDay['counts'] }>()
const { t, locale } = useI18n()
const localePath = useLocalePath()

const line = computed(() =>
  new Intl.ListFormat(locale.value, { type: 'unit', style: 'short' }).format(
    dayParts(props.counts).map((part) => t(`chat.day.${part.phrase}`, { count: part.count }, part.count)),
  ),
)
</script>

<template>
  <p data-testid="chat-day-line" class="text-sm text-muted-foreground">
    {{ line }} ·
    <NuxtLink :to="localePath('/orchestrator')" class="underline underline-offset-4">
      {{ t('chat.day.log') }}
    </NuxtLink>
  </p>
</template>
