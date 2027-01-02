<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The first items of the inbox. The rest is one click away in the inbox itself.
const props = withDefaults(defineProps<{ selected: string | null; limit?: number }>(), { limit: 10 })

const { t } = useI18n()
const localePath = useLocalePath()

const { query, items, total } = useInboxQuery()
const status = useViewState(query, () => items.value.length)
const shown = computed(() => items.value.slice(0, props.limit))
const hidden = computed(() => Math.max(0, total.value - shown.value.length))
</script>

<template>
  <OverviewList
    :title="t('overview.needsYou.title')"
    :count="query.data.value ? total : null"
    :status="status"
    :error="query.error.value"
    :empty-title="t('overview.needsYou.empty.title')"
    :empty-text="t('overview.needsYou.empty.text')"
    data-testid="overview-needs-you"
    @retry="query.refetch()"
  >
    <template v-if="total > 0" #more>
      <NuxtLink
        :to="localePath('/inbox')"
        class="text-sm text-muted-foreground underline-offset-4 hover:underline"
      >
        {{ hidden > 0 ? t('overview.needsYou.more', { count: hidden }) : t('overview.needsYou.showAll') }}
      </NuxtLink>
    </template>
    <li v-for="item in shown" :key="item.id">
      <OverviewInboxRow :item="item" :selected="selected === item.id" />
    </li>
  </OverviewList>
</template>
