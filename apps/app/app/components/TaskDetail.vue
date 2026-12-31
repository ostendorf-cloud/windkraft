<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CirclePause, GitMerge, Maximize2, Pencil, X } from '@lucide/vue'
import { priorities, type Schemas } from '@windkraft/api-client'

// A task in full: header, the form for the human step it waits on, state and step, the
// workflow as a line, actions, description and comments. It serves the page `/tasks/<id>` and
// the split next to a list. Text of tasks and comments is untrusted: it shows as safe Markdown.
const props = withDefaults(defineProps<{ taskId: string; variant?: 'page' | 'panel' }>(), {
  variant: 'page',
})
const emit = defineEmits<{ responded: [audience: Schemas['AttentionAudience'] | undefined] }>()

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()
const format = useFormat()
const label = useEnumLabel()
const notify = useNotify()
const mutations = useTaskMutations()

const id = computed(() => props.taskId)
const taskQuery = useTaskQuery(id)
const task = computed(() => taskQuery.data.value)
// While a request is open, title and description are the ones the person was shown with it.
const { shown, changed, showNew, answered, edited } = useShownRequest(id, task)
const title = computed(() => shown.value?.title ?? task.value?.title)
const description = computed(() => shown.value?.description ?? task.value?.description ?? '')
// The plan names tasks that overlap with this one. It shows above the plan while a person
// decides on it.
const overlap = computed(() =>
  task.value?.step_status === 'waiting_for_person' ? overlapOf(description.value) : undefined,
)
const status = useViewState(taskQuery, () => (task.value ? 1 : 0))
// What the orchestrator proposes for this task waits for a person, above the form of the step.
const proposals = useOrchestratorLogQuery(() => ({ state: 'proposed' as const, task_id: props.taskId }), {
  all: true,
})

const projects = useProjectListQuery(false)
const project = computed(() => projects.items.value.find((item) => item.id === task.value?.project_id))
// The steps of the revision this task runs on, which may be older than the workflow of its project.
const workflow = useWorkflowRevisionQuery(task)

// The outcomes of the waiting step that cancel the task. Only the findings of agents count their reasons.
const cancelingOutcomes = computed(() => {
  if (task.value?.created_by !== 'agent') return []
  const step = workflow.data.value?.steps.find((item) => item.key === task.value?.step_key)
  return (step?.outcomes ?? []).filter((outcome) => outcome.to === 'canceled').map((outcome) => outcome.key)
})

// The terminal of the step that runs: the session that holds the live run.
const sessions = useTaskSessionsQuery(id, () => !!task.value?.current_run_id)
const terminalLink = computed(() => {
  const runId = task.value?.current_run_id
  const session = runId
    ? sessions.data.value?.find((item) => item.runs.some((run) => run.id === runId))
    : undefined
  return session && runId ? { path: localePath(`/sessions/${session.id}`), query: { run: runId } } : null
})

const closeTo = computed(() => ({ path: route.path, query: { ...route.query, task: undefined } }))
const editing = ref(false)
watch(id, () => {
  editing.value = false
})
// The comment a round links to.
const revealed = ref<{ id: string } | null>(null)
watch(id, () => (revealed.value = null))

const suggestion = computed(() =>
  task.value?.suggestion_target
    ? t('task.suggestion', { target: label('task.suggestionTarget', task.value.suggestion_target) })
    : null,
)
const running = computed(() => task.value?.step_status === 'running')
// A step that waits may wait for a slot, or because no account may take it. The accounts that
// take no run name the second cause; only a waiting step asks for them. A task a dependency holds
// waits for neither.
const waitsForSlot = computed(
  () => task.value?.step_status === 'waiting' && !task.value.actions.includes('start_anyway'),
)
const providers = useProviderAccountsQuery(() => waitsForSlot.value)
const blockedAccounts = computed(() => {
  if (!waitsForSlot.value) return ''
  return (providers.data.value?.items ?? [])
    .filter((account) => account.blocked_by)
    .map((account) => `${account.name} (${label('provider.blocked', account.blocked_by ?? '')})`)
    .join(', ')
})
// Why the scheduler found no run for the waiting task, unless another notice of the page says it.
const { te } = useI18n()
const waitingReason = computed(() => {
  const current = task.value
  const reason = current?.waiting_reason
  if (!current || !reason || reason === 'dependency') return ''
  if (current.waits_for_paused_runner || current.kept_on_runner_reason || current.runners_not_ready.length)
    return ''
  const runner = current.runner_name
  if (reason === 'no_slot') {
    if (!runner) return t('task.waitingReason.slot')
    const key = current.waits_with_unpushed_work ? 'slotWithUnpushedWork' : 'slotOn'
    return t(`task.waitingReason.${key}`, { runner })
  }
  // The words of an account, of a runner and of the history, in this order. An unknown reason
  // shows its code.
  const known = ['provider.blocked', 'activity.runnerReason', 'activity.reason']
    .map((family) => `${family}.${reason}`)
    .find((key) => te(key))
  const text = known ? t(known) : reason
  return runner
    ? t('task.waitingReason.otherOn', { runner, reason: text })
    : t('task.waitingReason.other', { reason: text })
})
// The checks that failed and run again while the step waits for them.
const repeatingChecks = computed(() => repeatingCheckNames(task.value))
const stepName = computed(
  () =>
    workflow.data.value?.steps.find((step) => step.key === task.value?.step_key)?.name ??
    task.value?.step_key,
)

const priorityModel = computed({
  get: () => task.value?.priority ?? 'normal',
  set: async (priority: string) => {
    try {
      await mutations.setPriority.mutateAsync({ id: props.taskId, priority: priority as Schemas['Priority'] })
      notify.success(t('task.priorityChanged'))
    } catch (error) {
      notify.failure(error)
    }
  },
})

// With priority groups the page says where the task stands, and why when the project has no group.
const place = computed(() => {
  const current = task.value
  if (!current?.priority_group) return null
  if (current.priority === 'urgent') return t('priorityGroup.urgent')
  const text = priorityPlace(current, (value) => label('task.priority', value), t)
  return current.priority_group.name === null ? t('priorityGroup.placeWithoutGroup', { place: text }) : text
})

const releases = useReleaseListQuery(() => task.value?.project_id ?? null)
const versions = computed(() => versionsOf(releases.items.value))
const releaseModel = ref('')
// Two sources: only another task or another target resets the field, a read with the same
// values keeps what the person is typing.
watch(
  [() => props.taskId, () => task.value?.target_release],
  ([, target]) => (releaseModel.value = target ?? ''),
  { immediate: true },
)
async function setRelease(value: string) {
  if (value === (task.value?.target_release ?? '')) return
  try {
    await mutations.setTargetRelease.mutateAsync({ ids: [props.taskId], release: value || null })
    notify.success(t('releases.changed'))
  } catch (error) {
    releaseModel.value = task.value?.target_release ?? ''
    notify.failure(error)
  }
}
const shownRelease = computed(() => (task.value ? taskRelease(task.value) : null))
const releaseLink = computed(() => ({
  path: localePath('/releases'),
  query: { project: task.value?.project_id, release: shownRelease.value ?? undefined },
}))

// The heading takes the focus when the task opens and when another one is selected.
const heading = ref<HTMLElement | null>(null)
// Only a new task moves the focus. A read that brings new data for the same task must not,
// a person may be typing in a field.
let focusedFor: string | null = null
watch(
  [() => props.taskId, () => task.value?.id],
  async () => {
    if (!task.value || focusedFor === props.taskId) return
    focusedFor = props.taskId
    await nextTick()
    heading.value?.focus()
  },
  { immediate: true },
)
// The person asked for the new version: it starts at the top.
async function loadNewVersion() {
  showNew()
  await nextTick()
  heading.value?.focus()
}
function respondedTo(requestId: string) {
  answered(requestId)
  emit('responded', task.value?.attention_audience)
}
// The agent stopped and explains why. The explanation is the most important text of the task.
const blocked = computed(() => task.value?.attention_reason === 'agent_blocked')
</script>

<template>
  <section class="flex flex-col gap-6" :aria-label="variant === 'panel' ? t('task.detail.label') : undefined">
    <header v-if="task || variant === 'panel'" class="flex items-start justify-between gap-3">
      <div v-if="task" class="flex min-w-0 flex-col gap-1">
        <p class="text-sm text-muted-foreground tabular-nums">
          {{ t('task.number', { number: task.number }) }}
          <template v-if="project"> · {{ project.name }}</template>
        </p>
        <component
          :is="variant === 'page' ? 'h1' : 'h2'"
          ref="heading"
          tabindex="-1"
          class="text-xl font-semibold break-words outline-none"
        >
          {{ title }}
        </component>
      </div>
      <h1 v-else class="sr-only xl:hidden" tabindex="-1">{{ t('task.detail.label') }}</h1>
      <div class="ml-auto flex shrink-0 gap-1">
        <UiButton
          v-if="task"
          variant="ghost"
          size="icon-sm"
          :aria-label="t('task.edit.open')"
          @click="editing = true"
        >
          <Pencil />
        </UiButton>
        <UiButton
          v-if="task && variant === 'panel'"
          as-child
          variant="ghost"
          size="icon-sm"
          :aria-label="t('task.detail.openFull')"
        >
          <NuxtLink :to="localePath(`/tasks/${task.id}`)"><Maximize2 /></NuxtLink>
        </UiButton>
        <UiButton
          v-if="variant === 'panel'"
          as-child
          variant="ghost"
          size="icon-sm"
          :aria-label="t('task.detail.close')"
        >
          <NuxtLink :to="closeTo"><X /></NuxtLink>
        </UiButton>
      </div>
    </header>
    <ViewState
      size="page"
      shape="detail"
      :status="status"
      :error="status === 'error' ? taskQuery.error.value : undefined"
      @retry="taskQuery.refetch()"
    >
      <template v-if="task">
        <UiAlert v-if="task.waits_for_paused_runner" role="status" data-testid="task-runner-paused">
          <CirclePause />
          <UiAlertDescription class="min-w-0 wrap-anywhere">
            <p>{{ t('task.runnerPaused.text') }}</p>
            <NuxtLink :to="localePath('/runners')" class="underline underline-offset-4">{{
              t('task.runnerPaused.link')
            }}</NuxtLink>
          </UiAlertDescription>
        </UiAlert>

        <UiAlert v-if="task.kept_on_runner_reason" role="status" data-testid="task-kept-on-runner">
          <CirclePause />
          <UiAlertDescription class="min-w-0 wrap-anywhere">
            <p>{{ t('task.keptOnRunner', { runner: task.runner_name }) }}</p>
            <!-- The alert of a runner that is not ready already has the reason. -->
            <p v-if="!task.runners_not_ready.length">{{ task.kept_on_runner_reason }}</p>
          </UiAlertDescription>
        </UiAlert>

        <UiAlert
          v-for="runner in task.runners_not_ready"
          :key="runner.runner_id"
          variant="destructive"
          role="status"
          data-testid="task-runner-not-ready"
        >
          <CircleAlert />
          <UiAlertTitle class="line-clamp-none min-w-0 wrap-anywhere">{{
            t('task.runnerNotReady.title', { name: runner.name })
          }}</UiAlertTitle>
          <UiAlertDescription class="min-w-0 wrap-anywhere">
            <p>{{ runner.reason }}</p>
            <NuxtLink :to="localePath('/runners')" class="underline underline-offset-4">{{
              t('task.runnerNotReady.link')
            }}</NuxtLink>
          </UiAlertDescription>
        </UiAlert>

        <UiAlert v-if="task.hold" role="status" data-testid="task-hold">
          <UiAlertTitle>{{ t('task.hold.heading') }}</UiAlertTitle>
          <UiAlertDescription class="min-w-0 wrap-anywhere">
            <p>{{ task.hold.reason }}</p>
            <p v-if="task.hold.until_task">
              {{ t('task.hold.waitsFor') }}
              <NuxtLink
                :to="localePath(`/tasks/${task.hold.until_task.id}`)"
                class="underline underline-offset-4"
                >#{{ task.hold.until_task.number }} {{ task.hold.until_task.title }}</NuxtLink
              >
            </p>
            <p>
              {{
                task.hold.held_by.by_orchestrator
                  ? t('task.hold.byOrchestrator', { time: format.dateTime(task.hold.created_at) })
                  : t('task.hold.byPerson', {
                      name: task.hold.held_by.user?.github_login ?? '',
                      time: format.dateTime(task.hold.created_at),
                    })
              }}
            </p>
          </UiAlertDescription>
        </UiAlert>

        <UiAlert v-if="task.no_reaction_since" role="status">
          <UiAlertTitle class="line-clamp-none">{{
            task.person_reason === 'orchestrator_limit'
              ? t('orchestrator.notReacting.limitTitle')
              : t('inbox.noReactionSince', { time: format.dateTime(task.no_reaction_since) })
          }}</UiAlertTitle>
        </UiAlert>

        <UiAlert v-if="task.passed_on_reason">
          <UiAlertTitle>{{ t('task.action.passedOn') }}</UiAlertTitle>
          <UiAlertDescription class="min-w-0 wrap-anywhere">{{ task.passed_on_reason }}</UiAlertDescription>
        </UiAlert>

        <section
          v-if="proposals.items.value.length > 0"
          class="flex min-w-0 flex-col gap-3"
          :aria-label="t('orchestrator.proposals')"
        >
          <component :is="variant === 'page' ? 'h2' : 'h3'" class="text-sm font-semibold">
            {{ t('orchestrator.proposals') }}
          </component>
          <OrchestratorEntries
            :entries="proposals.items.value"
            :answerable="changed ? null : (shown?.request.id ?? null)"
          />
        </section>

        <RespondForm
          v-if="shown"
          :key="task.id"
          :task-id="task.id"
          :request="shown.request"
          :changed="changed"
          :level="variant === 'page' ? 'h2' : 'h3'"
          :canceling-outcomes="cancelingOutcomes"
          @show-new="loadNewVersion"
          @responded="respondedTo"
        />

        <dl class="grid grid-cols-[auto_1fr] items-center gap-x-6 gap-y-3 text-sm">
          <dt class="text-muted-foreground">{{ t('task.field.state') }}</dt>
          <dd class="flex flex-wrap items-center gap-2">
            <TaskStateBadge :state="task.state" />
            <ItemLevelBadge v-if="task.attention_level" :level="task.attention_level" />
            <UiBadge v-if="suggestion" variant="secondary">{{ suggestion }}</UiBadge>
            <UiBadge v-if="task.created_by === 'system'" variant="secondary">
              {{ t('task.createdBySystem') }}
            </UiBadge>
          </dd>
          <template v-if="task.step_key">
            <dt class="text-muted-foreground">{{ t('task.field.step') }}</dt>
            <dd class="flex items-center gap-2">
              <RotorMark v-if="running" turning />
              <span>{{ stepName }}</span>
              <span v-if="task.step_status" class="text-muted-foreground">
                {{ label('task.stepStatus', task.step_status) }}
              </span>
              <NuxtLink
                v-if="terminalLink"
                :to="terminalLink"
                class="text-primary underline underline-offset-4"
              >
                {{ t('task.openTerminal') }}
              </NuxtLink>
            </dd>
            <dd
              v-if="waitingReason"
              class="col-start-2 min-w-0 text-sm wrap-anywhere text-muted-foreground"
              role="status"
              data-testid="task-waiting-reason"
            >
              {{ waitingReason }}
            </dd>
            <dd v-if="blockedAccounts" class="col-start-2 text-sm text-muted-foreground" role="status">
              {{ t('task.waitingBlocked', { accounts: blockedAccounts }) }}
            </dd>
            <dd
              v-if="repeatingChecks"
              class="col-start-2 min-w-0 text-sm wrap-anywhere text-muted-foreground"
              role="status"
            >
              {{ t('task.repeatingChecks', { checks: repeatingChecks }) }}
            </dd>
            <dd
              v-if="task.check_limited_until"
              class="col-start-2 text-sm text-muted-foreground"
              role="status"
            >
              {{ t('task.checkLimited', { time: format.time(task.check_limited_until) }) }}
            </dd>
            <dd v-if="task.merge_held_since" class="col-start-2 text-sm text-muted-foreground" role="status">
              {{ t('task.mergeHeld', { time: format.dateTime(task.merge_held_since) }) }}
              <NuxtLink :to="localePath('/projects')" class="text-primary underline underline-offset-4">
                {{ t('task.mergeHeldProject') }}
              </NuxtLink>
            </dd>
          </template>
          <dt class="text-muted-foreground">
            <label for="task-priority">{{ t('task.field.priority') }}</label>
          </dt>
          <dd>
            <UiNativeSelect id="task-priority" v-model="priorityModel">
              <UiNativeSelectOption v-for="priority in priorities" :key="priority" :value="priority">
                {{ label('task.priority', priority) }}
              </UiNativeSelectOption>
            </UiNativeSelect>
          </dd>
          <dd v-if="place" class="col-start-2 text-sm text-muted-foreground" data-testid="task-place">
            {{ place }}
          </dd>
          <dt class="self-start pt-2 text-muted-foreground">{{ t('task.field.release') }}</dt>
          <dd class="flex min-w-0 flex-col items-start gap-1">
            <ReleaseField
              :key="task.id"
              v-model="releaseModel"
              :label="t('releases.field.planned')"
              :versions="versions"
              hide-label
              apply
              class="max-w-[720px] gap-1"
              @commit="setRelease"
            />
            <span v-if="task.released_in">{{ t('releases.releasedIn', { version: task.released_in }) }}</span>
            <NuxtLink v-if="shownRelease" :to="releaseLink" class="text-primary underline underline-offset-4">
              {{ t('releases.openRelease') }}
            </NuxtLink>
          </dd>
          <dt class="text-muted-foreground">{{ t('task.field.askLevel') }}</dt>
          <dd>{{ label('task.askLevel', task.ask_level) }}</dd>
          <dt class="text-muted-foreground">{{ t('task.field.updated') }}</dt>
          <dd>{{ format.dateTime(task.updated_at) }}</dd>
        </dl>

        <TaskHandover :task="task" :level="variant === 'page' ? 'h2' : 'h3'" />

        <WorkflowProgress
          v-if="workflow.data.value"
          :steps="workflow.data.value.steps"
          :current="task.step_key"
        />

        <UiAlert v-if="task.attention_reason && blocked" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertTitle>{{ label('task.attention', task.attention_reason) }}</UiAlertTitle>
          <UiAlertDescription class="min-w-0 wrap-anywhere">
            <MarkdownText v-if="task.attention_detail" :source="task.attention_detail" class="text-base" />
          </UiAlertDescription>
        </UiAlert>
        <UiAlert v-else-if="task.attention_reason" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertTitle>{{ label('task.attention', task.attention_reason) }}</UiAlertTitle>
          <UiAlertDescription v-if="task.attention_detail">{{ task.attention_detail }}</UiAlertDescription>
        </UiAlert>

        <TaskDependencies
          :key="`dependencies-${task.id}`"
          :task="task"
          :level="variant === 'page' ? 'h2' : 'h3'"
        />

        <TaskReports :task="task" :level="variant === 'page' ? 'h2' : 'h3'" />

        <TaskActions :key="task.id" :task="task" :workflow="workflow.data.value" />

        <UiAlert v-if="overlap" role="note">
          <GitMerge />
          <UiAlertTitle>{{ t('task.detail.overlap') }}</UiAlertTitle>
          <UiAlertDescription class="min-w-0 wrap-anywhere">
            <MarkdownText :source="overlap" class="text-base" />
          </UiAlertDescription>
        </UiAlert>

        <section class="flex flex-col gap-2" :aria-label="t('task.field.description')">
          <MarkdownText v-if="description" :source="description" />
          <p v-else class="text-sm text-muted-foreground">{{ t('task.detail.noDescription') }}</p>
        </section>

        <TaskRounds
          :key="`rounds-${task.id}`"
          :task-id="task.id"
          :level="variant === 'page' ? 'h2' : 'h3'"
          @show="revealed = { id: $event }"
        />

        <UiSeparator />
        <TaskOpinions
          :key="`opinions-${task.id}`"
          :task-id="task.id"
          :level="variant === 'page' ? 'h2' : 'h3'"
        />

        <UiSeparator />
        <TaskUsage
          :task-id="task.id"
          :limits="task.limits_effective"
          :level="variant === 'page' ? 'h2' : 'h3'"
        />

        <UiSeparator />
        <TaskComments :task-id="task.id" :level="variant === 'page' ? 'h2' : 'h3'" :reveal="revealed" />

        <EditTaskDialog :key="`edit-${task.id}`" v-model:open="editing" :task="task" @saved="edited" />
      </template>
    </ViewState>
  </section>
</template>
