<script setup lang="ts">
const { t } = useI18n()
const format = useFormat()
useHead({ title: () => t('nav.runners') })

const { query, items } = useRunnerListQuery()
const status = useViewState(query, () => items.value.length)

type Runner = (typeof items.value)[number]
function stateLabel(runner: Runner): string {
  if (!runner.enabled) return t('runners.state.disabled')
  return runner.connected ? t('runners.state.connected') : t('runners.state.disconnected')
}
function variant(runner: Runner) {
  if (!runner.enabled) return 'outline'
  return runner.connected ? 'secondary' : 'destructive'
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
      <li v-for="runner in items" :key="runner.id">
        <UiItem variant="outline" size="sm">
          <UiItemContent>
            <UiItemTitle>{{ runner.name }}</UiItemTitle>
            <UiItemDescription>
              {{ t('runners.account', { account: runner.account }) }}
              <template v-if="runner.last_seen_at">
                · {{ t('runners.lastSeen', { time: format.relative(runner.last_seen_at) }) }}
              </template>
            </UiItemDescription>
            <ul v-if="runner.problems.length" class="text-sm text-destructive">
              <li v-for="problem in runner.problems" :key="problem">{{ problem }}</li>
            </ul>
          </UiItemContent>
          <UiItemActions>
            <UiBadge :variant="variant(runner)">{{ stateLabel(runner) }}</UiBadge>
          </UiItemActions>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
