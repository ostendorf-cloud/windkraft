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
  <OverviewSection
    :title="
      total > 0 ? t('overview.needsYou.titleWithCount', { count: total }) : t('overview.needsYou.title')
    "
    :status="status"
    :error="query.error.value"
    :empty-title="t('overview.needsYou.empty.title')"
    :empty-text="t('overview.needsYou.empty.text')"
    @retry="query.refetch()"
  >
    <ul class="flex flex-col gap-2" data-testid="overview-needs-you">
      <li v-for="item in shown" :key="item.id">
        <InboxRow :item="item" :selected="selected" />
      </li>
    </ul>
    <UiButton as-child variant="outline" size="sm" class="self-start">
      <NuxtLink :to="localePath('/inbox')">
        {{ hidden > 0 ? t('overview.needsYou.more', { count: hidden }) : t('overview.needsYou.showAll') }}
      </NuxtLink>
    </UiButton>
  </OverviewSection>
</template>
