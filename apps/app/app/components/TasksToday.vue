<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The numbers of today: open, closed today, running and waiting. Open is running plus waiting.
const props = defineProps<{ project?: string | null }>()

const { t } = useI18n()
const format = useFormat()
const today = useActivityTodayQuery(() => ({ project: props.project }))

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
    <UiAlert v-if="!today.data.value && today.status.value === 'error'" variant="destructive" role="alert">
      <UiAlertDescription>
        <p>{{ t('activity.today.failed') }}</p>
        <UiButton variant="outline" size="sm" class="mt-3" @click="today.refetch()">{{
          t('states.error.retry')
        }}</UiButton>
      </UiAlertDescription>
    </UiAlert>
    <UiSkeleton v-else-if="!today.data.value" class="h-24" />
    <dl v-else class="grid grid-cols-2 gap-3 lg:grid-cols-4">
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
    <p v-if="utcDays" class="mt-2 text-sm text-muted-foreground" role="status" data-testid="today-utc">
      {{ t('activity.utcDays', { zone }) }}
    </p>
  </section>
</template>
