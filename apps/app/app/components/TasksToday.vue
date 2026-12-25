<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The numbers of today: open, closed today, running and waiting. Open is running plus waiting.
const props = defineProps<{ project?: string | null }>()

const { t } = useI18n()
const format = useFormat()
const today = useActivityTodayQuery(() => ({ project: props.project }))
const status = useViewState(today, () => (today.data.value ? 1 : 0))

// The day can change without an event.
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => void today.refetch(), 60_000)
})
onUnmounted(() => clearInterval(timer))

// The zone of the answer is UTC when the server does not know the one of the browser.
const zone = viewerZone()
const utcDays = computed(() => !!today.data.value && today.data.value.time_zone !== zone)

const tiles = computed(() => {
  const d = today.data.value
  if (!d) return []
  const n = format.number
  const rest = d.waiting.total - d.waiting.runner - d.waiting.person
  return [
    { key: 'open', value: n(d.open), lines: [t('activity.today.backlog', { count: n(d.backlog) })] },
    {
      key: 'closed',
      value: n(d.closed.done + d.closed.canceled),
      lines: [
        t('activity.today.done', { count: n(d.closed.done) }),
        t('activity.today.canceled', { count: n(d.closed.canceled) }),
      ],
    },
    { key: 'running', value: n(d.running), lines: [] },
    {
      key: 'waiting',
      value: n(d.waiting.total),
      lines: [
        t('activity.today.forRunner', { count: n(d.waiting.runner) }),
        t('activity.today.forYou', { count: n(d.waiting.person) }),
        t('activity.today.forRest', { count: n(rest) }),
      ],
    },
  ]
})
</script>

<template>
  <section :aria-label="t('activity.today.title')" data-testid="tasks-today">
    <ViewState
      :status="status"
      :error="status === 'error' ? today.error.value : undefined"
      :error-title="t('activity.today.failed')"
      @retry="today.refetch()"
    >
      <template #skeleton>
        <LoadingSkeleton shape="tiles">
          <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <UiSkeleton v-for="n in 4" :key="n" class="h-24" />
          </div>
        </LoadingSkeleton>
      </template>
      <dl class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div v-for="tile in tiles" :key="tile.key" class="min-w-0 rounded-lg border p-3">
          <dt class="text-sm text-muted-foreground">{{ t(`activity.today.${tile.key}`) }}</dt>
          <dd class="text-2xl font-semibold tabular-nums" :data-testid="`today-${tile.key}`">
            {{ tile.value }}
          </dd>
          <dd v-for="line in tile.lines" :key="line" class="text-xs text-muted-foreground tabular-nums">
            {{ line }}
          </dd>
        </div>
      </dl>
    </ViewState>
    <p v-if="utcDays" class="mt-2 text-sm text-muted-foreground" role="status" data-testid="today-utc">
      {{ t('activity.utcDays', { zone }) }}
    </p>
  </section>
</template>
