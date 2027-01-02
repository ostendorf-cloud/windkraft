<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// What is left of each account: the limit that ends first, and how long it lasts. A row opens the details.
const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()
const details = useOverviewDetails()
const now = useNow()

const accounts = useProviderAccountsQuery()
const status = useViewState(accounts, () => accounts.data.value?.items.length ?? 0)

const maxRows = 6
const rows = computed(() =>
  (accounts.data.value?.items ?? []).slice(0, maxRows).map((account) => ({
    account,
    name: t('overview.accounts.name', {
      program: t(`providers.name.${account.provider}`),
      account: account.name,
    }),
    limit: tightestLimit(account.limits, account.provider, now.value)?.limit ?? account.limits[0] ?? null,
    paused: pausedUntil(account, now.value),
  })),
)
const more = computed(() => (accounts.data.value?.items.length ?? 0) - rows.value.length)
</script>

<template>
  <OverviewCard
    :title="t('overview.usage.title')"
    :to="localePath('/providers')"
    :status="status"
    :error="accounts.error.value"
    :empty-text="t('overview.usage.empty.title')"
    data-testid="overview-accounts"
    @retry="accounts.refetch()"
  >
    <OverviewBlockers about="accounts" class="mt-2" />
    <ul v-if="rows.length > 0" class="mt-3 flex flex-col gap-3">
      <li v-for="row in rows" :key="row.account.name">
        <NuxtLink
          :to="details.to('accounts')"
          :data-item="`account-${row.account.name}`"
          class="block rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        >
          <ProviderLimitBar
            v-if="row.limit"
            :limit="row.limit"
            :provider="row.account.provider"
            :reserve="row.account.reserve_percent"
            :name="row.name"
          />
          <template v-else>
            <p class="text-sm wrap-anywhere">{{ row.name }}</p>
            <p class="text-[12.5px] text-muted-foreground">
              {{ t('providers.limit.unavailable.not_reported') }}
            </p>
          </template>
          <p v-if="row.paused" class="text-[12.5px] font-medium text-destructive">
            {{ t('overview.stats.paused', { time: format.dateTime(row.paused) }) }}
          </p>
        </NuxtLink>
      </li>
    </ul>
    <p v-if="more > 0" class="mt-3 text-sm">
      <NuxtLink :to="localePath('/providers')" class="text-muted-foreground underline underline-offset-4">{{
        t('overview.accounts.more', { count: more }, more)
      }}</NuxtLink>
    </p>
  </OverviewCard>
</template>
