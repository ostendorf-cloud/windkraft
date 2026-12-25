<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// What the header of a phone shows in place of the status line: how many items need the person and the worst
// limit. It does not refetch the accounts: `StatusLine` stays mounted on a phone and does that every minute.
const { t } = useI18n()
const localePath = useLocalePath()

const waiting = useInboxCountQuery()
const accounts = useProviderAccountsQuery()
const now = useNow()

const needYou = computed(() => waiting.data.value ?? 0)
const worst = computed(() => worstStatus(providerStatuses(accounts.data.value?.items, now.value)))
</script>

<template>
  <div class="flex items-center gap-2 text-sm text-muted-foreground">
    <NuxtLink
      v-if="needYou > 0"
      :to="localePath('/inbox')"
      class="inline-flex min-h-6 min-w-6 items-center justify-center rounded-full"
      :aria-label="t('statusLine.needYou', { count: needYou }, needYou)"
      data-testid="phone-need-you"
    >
      <UiBadge variant="secondary" class="h-6 min-w-6 justify-center rounded-full tabular-nums">
        {{ needYou }}
      </UiBadge>
    </NuxtLink>
    <ProviderStatusButton
      v-if="worst"
      :status="worst"
      :now="now"
      short
      class="whitespace-nowrap"
      data-testid="phone-limit"
    />
  </div>
</template>
