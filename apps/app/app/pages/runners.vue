<script setup lang="ts">
const { t } = useI18n()
const format = useFormat()
useHead({ title: () => t('nav.runners') })

const { query, items } = useRunnerListQuery()
const status = useViewState(query, () => items.value.length)

function stateLabel(runner: (typeof items.value)[number]): string {
  if (!runner.enabled) return t('runners.state.disabled')
  return runner.connected ? t('runners.state.connected') : t('runners.state.disconnected')
}
function tone(runner: (typeof items.value)[number]) {
  if (!runner.enabled) return 'neutral'
  return runner.connected ? 'accent' : 'destructive'
}
</script>

<template>
  <ViewFrame
    :title="t('nav.runners')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('runners.empty.title')"
    :empty-text="t('runners.empty.text')"
    @retry="query.refetch()"
  >
    <ul class="flex flex-col gap-2">
      <li
        v-for="runner in items"
        :key="runner.id"
        class="flex flex-col gap-2 rounded-control border px-4 py-3"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="font-medium">{{ runner.name }}</span>
          <BaseBadge :tone="tone(runner)">{{ stateLabel(runner) }}</BaseBadge>
        </div>
        <p class="text-sm text-muted-foreground">
          {{ t('runners.account', { account: runner.account }) }}
          <template v-if="runner.last_seen_at">
            · {{ t('runners.lastSeen', { time: format.relative(runner.last_seen_at) }) }}</template
          >
        </p>
        <ul v-if="runner.problems.length" class="text-sm text-destructive">
          <li v-for="problem in runner.problems" :key="problem">{{ problem }}</li>
        </ul>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
