<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronRight } from '@lucide/vue'

// The tasks that run now, checks included, and below them how many wait for what.
const props = defineProps<{ selected: string | null }>()

const { t } = useI18n()
const format = useFormat()
const route = useRoute()
const localePath = useLocalePath()
const now = useNow()

const { query, items } = useTaskListQuery({ step_statuses: stepStatusesForFilter(runningTaskFilter) })
const status = useViewState(query, () => items.value.length)
const scheduler = useSchedulerQuery()
const total = computed(
  () => scheduler.data.value?.running_tasks ?? (query.data.value ? items.value.length : null),
)

const sessions = useSessionListQuery({ running: true }, { all: true })
const runs = computed(() => runsOfTasks(items.value, sessions.items.value))
const projects = useProjectListQuery(false)
const projectNames = computed(() => new Map(projects.items.value.map((item) => [item.id, item.name])))

const rows = computed(() =>
  items.value.map((task) => {
    const run = runs.value.get(task.id)
    const seconds = secondsSince(run?.startedAt, now.value)
    return {
      task,
      project: projectNames.value.get(task.project_id),
      to: { query: { ...route.query, details: undefined, proposal: undefined, task: task.id } },
      line: run
        ? t('overview.running.agent', { agent: t(`providers.name.${run.agentType}`), runner: run.runnerName })
        : task.step_status === 'checking'
          ? t('overview.running.check')
          : null,
      time: seconds === null ? '' : format.duration(seconds, { short: true }),
    }
  }),
)
const allRunning = computed(() => localePath({ path: '/tasks', query: { state: runningTaskFilter } }))

const today = useActivityTodayQuery({})
const groups = computed(() => waitGroups(today.data.value?.waiting))
const opened = ref<WaitReason | null>(null)
const shownGroup = computed(() => groups.value.find((group) => group.reason === opened.value) ?? null)
const panelId = useId()

// Only the list of the waiting tasks says which ones a dependency holds. It is read once somebody asks.
const waiting = useTaskListQuery(() => ({ step_statuses: stepStatusesForFilter(waitingTaskFilter) }), {
  all: true,
  enabled: () => opened.value === 'dependency',
})
const held = computed(() =>
  waiting.items.value.flatMap((task) => {
    const value = waitingFor(task)
    return value
      ? [{ task, numbers: value.more > 0 ? `${value.numbers} +${value.more}` : value.numbers }]
      : []
  }),
)
const links: Record<WaitReason, { path: string; query?: Record<string, string>; key: string }> = {
  runner: { path: '/tasks', query: { state: waitingTaskFilter }, key: 'overview.waitingLink.tasks' },
  dependency: { path: '/tasks', query: { state: waitingTaskFilter }, key: 'overview.waitingLink.tasks' },
  limit: { path: '/providers', key: 'overview.waitingLink.accounts' },
  orchestrator: { path: '/inbox', key: 'overview.waitingLink.inbox' },
  other: { path: '/activity', query: { view: 'hold-ups' }, key: 'overview.waitingLink.holdUps' },
}
</script>

<template>
  <div class="min-w-0">
    <OverviewList
      :title="t('overview.running.title')"
      :count="total"
      :status="status"
      :error="query.error.value"
      :empty-title="t('overview.running.empty.title')"
      :empty-text="t('overview.running.empty.text')"
      data-testid="overview-running"
      @retry="query.refetch()"
    >
      <template v-if="total !== null && total > items.length" #more>
        <NuxtLink :to="allRunning" class="text-sm text-muted-foreground underline-offset-4 hover:underline">
          {{ t('overview.running.showAll') }}
        </NuxtLink>
      </template>
      <li v-for="row in rows" :key="row.task.id">
        <OverviewTaskRow
          :id="row.task.id"
          :to="row.to"
          :title="row.task.title"
          :project="row.project"
          :line="row.line"
          :task-id="row.task.id"
          :step-key="row.task.step_key"
          :time="row.time"
          :selected="props.selected === row.task.id"
        />
      </li>
    </OverviewList>
    <LoadError
      v-if="sessions.query.error.value"
      class="mt-3"
      :error="sessions.query.error.value"
      :title="t('overview.hosts.runsFailed')"
      @retry="sessions.query.refetch()"
    />
    <div v-if="groups.length > 0" class="mt-5" data-testid="overview-waiting">
      <div
        class="grid grid-cols-2 gap-x-6 gap-y-2 px-0.5 @2xl/page-frame:flex @2xl/page-frame:flex-wrap @2xl/page-frame:gap-x-7"
      >
        <button
          v-for="group in groups"
          :key="group.reason"
          type="button"
          class="inline-flex min-h-6 max-w-full items-start gap-1 rounded-sm text-left text-sm font-semibold text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
          :aria-expanded="opened === group.reason"
          :aria-controls="opened === group.reason ? panelId : undefined"
          @click="opened = opened === group.reason ? null : group.reason"
        >
          <ChevronRight
            class="mt-0.5 size-4 shrink-0 transition-transform motion-reduce:transition-none"
            :class="opened === group.reason ? 'rotate-90' : ''"
            aria-hidden="true"
          />
          {{ t(`overview.waiting.${group.reason}`, { count: group.count }, group.count) }}
        </button>
      </div>
      <div v-if="shownGroup" :id="panelId" class="mt-3 rounded-xl border bg-card p-4 text-sm">
        <p class="text-muted-foreground">{{ t(`overview.waiting.text.${shownGroup.reason}`) }}</p>
        <template v-if="shownGroup.reason === 'dependency'">
          <LoadError
            v-if="waiting.query.error.value"
            class="mt-3"
            :error="waiting.query.error.value"
            @retry="waiting.query.refetch()"
          />
          <ul v-if="held.length > 0" class="mt-3 flex flex-col gap-2">
            <li v-for="item in held" :key="item.task.id" class="min-w-0 wrap-anywhere">
              <NuxtLink
                :to="{
                  query: { ...route.query, details: undefined, proposal: undefined, task: item.task.id },
                }"
                :data-item="item.task.id"
                class="underline underline-offset-4"
                >{{ item.task.title }}</NuxtLink
              >
              <span class="text-muted-foreground">
                · {{ t('dependencies.row', { numbers: item.numbers }) }}</span
              >
            </li>
          </ul>
        </template>
        <p class="mt-3">
          <NuxtLink
            :to="localePath({ path: links[shownGroup.reason].path, query: links[shownGroup.reason].query })"
            class="text-primary underline underline-offset-4"
            >{{ t(links[shownGroup.reason].key) }}</NuxtLink
          >
        </p>
      </div>
    </div>
  </div>
</template>
