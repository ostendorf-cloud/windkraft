<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronRight } from '@lucide/vue'

// What was finished today: tasks and published releases. It leads to Activity, also at zero.
const { t } = useI18n()
const localePath = useLocalePath()

const today = useActivityTodayQuery({})
const projects = useProjectListQuery(false)
const projectIds = computed(() => {
  const { query, items } = projects
  return query.data.value && !query.hasNextPage.value ? items.value.map((item) => item.id).sort() : null
})
// The day is the one the server counted the tasks in, so both numbers are of the same day.
const day = computed(() =>
  today.data.value ? { date: today.data.value.date, timeZone: today.data.value.time_zone } : null,
)
const releases = useReleasesOnDayQuery(projectIds, day)

// The day can change without an event.
const now = useNow()
watch(now, () => void today.refetch())

const status = useViewState(today, () => (today.data.value ? 1 : 0))
const text = computed(() => {
  const done = today.data.value?.closed.done ?? 0
  const tasks = t('overview.finished.tasks', { count: done }, done)
  const published = releases.data.value
  if (!published || published.failed > 0) return tasks
  return `${tasks}, ${t('overview.finished.releases', { count: published.count }, published.count)}`
})
const incomplete = computed(
  () => !!projects.query.error.value || !!releases.error.value || (releases.data.value?.failed ?? 0) > 0,
)
function retry() {
  if (projects.query.error.value) void projects.query.refetch()
  void releases.refetch()
}
</script>

<template>
  <div class="min-w-0 rounded-xl border bg-card" data-testid="overview-finished">
    <NuxtLink
      :to="localePath('/activity')"
      class="flex items-start justify-between gap-3 rounded-xl px-4.5 py-4 outline-none hover:bg-accent/50 focus-visible:ring-3 focus-visible:ring-ring/50"
    >
      <span class="min-w-0">
        <span class="block text-[15px] font-semibold">{{ t('overview.finished.title') }}</span>
        <span v-if="status === 'content'" class="mt-1 block text-sm text-muted-foreground">{{ text }}</span>
      </span>
      <ChevronRight class="mt-1 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
    </NuxtLink>
    <LoadError
      v-if="status === 'error'"
      class="m-4 mt-0"
      :error="today.error.value"
      :title="t('activity.today.failed')"
      @retry="today.refetch()"
    />
    <p v-else-if="incomplete" class="px-4.5 pb-4 text-sm" role="status">
      {{ t('overview.finished.incomplete') }}
      <button type="button" class="font-medium underline underline-offset-4" @click="retry">
        {{ t('states.error.retry') }}
      </button>
    </p>
  </div>
</template>
