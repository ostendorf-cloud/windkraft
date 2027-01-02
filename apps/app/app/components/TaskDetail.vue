<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronDown, CircleAlert, CirclePause, Maximize2, Pencil } from '@lucide/vue'
import { priorities, type Schemas } from '@windkraft/api-client'

// A task in full: what it asks the person first, then its way through the workflow, the few facts and the
// description. Everything else is behind More. It serves the page `/tasks/<id>`, where the description and the
// rest are open, and the panel beside a list. Text of tasks and comments is untrusted: it shows as safe Markdown.
const props = withDefaults(defineProps<{ taskId: string; variant?: 'page' | 'panel' }>(), {
  variant: 'page',
})
const emit = defineEmits<{ responded: [audience: Schemas['AttentionAudience'] | undefined] }>()

const { t } = useI18n()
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
const status = useViewState(taskQuery, () => (task.value ? 1 : 0))
// The server says that there is no such task: asking again cannot help.
const missing = computed(() => describeFailure(taskQuery.error.value).code === 'not_found')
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

// The sessions say which agent worked on a step and how long. The one with the live run has the terminal.
const sessions = useTaskSessionsQuery(id, true)
const terminalLink = computed(() => {
  const runId = task.value?.current_run_id
  const session = runId
    ? sessions.data.value?.find((item) => item.runs.some((run) => run.id === runId))
    : undefined
  return session && runId ? { path: localePath(`/sessions/${session.id}`), query: { run: runId } } : null
})

const UiSheetTitle = resolveComponent('UiSheetTitle')
/** A line above a part that belongs to the same task. */
const divided = 'border-t pt-4'
const level = computed(() => (props.variant === 'page' ? 'h2' : 'h3'))
const editing = ref(false)
// The page is the full view: nothing is folded there, except a description that the approval above it holds.
const folded = ref<boolean | null>(null)
const describing = computed({
  get: () =>
    folded.value === null
      ? props.variant === 'page' && shown.value?.request.kind !== 'approval'
      : !folded.value,
  set: (open: boolean) => {
    folded.value = !open
  },
})
const more = ref(props.variant === 'page')
watch(id, () => {
  editing.value = false
  folded.value = null
  more.value = props.variant === 'page'
})
const moreId = useId()
// The comment a round links to.
const revealed = ref<{ id: string } | null>(null)
watch(id, () => (revealed.value = null))

const suggestion = computed(() =>
  task.value?.suggestion_target
    ? t('task.suggestion', { target: label('task.suggestionTarget', task.value.suggestion_target) })
    : null,
)
const taskUsage = useTaskUsageQuery(id)
const usedTokens = computed(() => {
  const total = taskUsage.data.value?.total
  if (!total) return null
  return total.input_tokens + total.output_tokens + total.cache_read_tokens + total.cache_creation_tokens
})
const openLinks = computed(() =>
  (task.value?.blocked_by ?? []).filter((link) => !link.waived && link.state !== 'done'),
)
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
// Whether the row "Waits for" has a cause to name.
const waitsForSomething = computed(
  () =>
    !!openLinks.value.length ||
    !!waitingReason.value ||
    !!blockedAccounts.value ||
    !!repeatingChecks.value ||
    !!task.value?.check_limited_until ||
    !!task.value?.merge_held_since ||
    !!task.value?.hold,
)
// A waiting step without a cause in the row has it in another notice of the page, or the server has not recorded
// it yet: then the row is left out, because "nothing" would be wrong.
const showsWaits = computed(() => waitsForSomething.value || task.value?.step_status !== 'waiting')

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
const heading = ref<HTMLElement | { $el: HTMLElement } | null>(null)
function focusHeading() {
  const element = heading.value
  ;(element && '$el' in element ? element.$el : element)?.focus()
}
// Only a new task moves the focus. A read that brings new data for the same task must not,
// a person may be typing in a field.
let focusedFor: string | null = null
watch(
  [() => props.taskId, () => task.value?.id],
  async () => {
    if (!task.value || focusedFor === props.taskId) return
    focusedFor = props.taskId
    await nextTick()
    focusHeading()
  },
  { immediate: true },
)
// The person asked for the new version: it starts at the top.
async function loadNewVersion() {
  showNew()
  await nextTick()
  focusHeading()
}
function respondedTo(requestId: string) {
  answered(requestId)
  emit('responded', task.value?.attention_audience)
}
const summary = computed(() => {
  const current = task.value
  if (!current) return ''
  return [
    project.value?.name,
    t('task.number', { number: current.number }),
    t(`task.priorityLong.${current.priority}`),
  ]
    .filter(Boolean)
    .join(' · ')
})
// The agent stopped and explains why. The explanation is the most important text of the task.
const blocked = computed(() => task.value?.attention_reason === 'agent_blocked')
</script>

<template>
  <section
    class="flex flex-col gap-5"
    :class="variant === 'page' ? 'max-w-[48rem]' : ''"
    :aria-label="variant === 'panel' ? t('task.detail.label') : undefined"
  >
    <header class="flex items-start gap-3" :class="variant === 'panel' ? 'min-h-9 pr-10' : ''">
      <template v-if="task">
        <EntityMark :project="project?.name ?? task.title" />
        <div class="min-w-0">
          <component
            :is="variant === 'page' ? 'h1' : UiSheetTitle"
            ref="heading"
            tabindex="-1"
            class="text-lg leading-snug font-semibold wrap-anywhere outline-none"
          >
            {{ title }}
          </component>
          <p class="text-sm wrap-anywhere text-muted-foreground tabular-nums">{{ summary }}</p>
        </div>
      </template>
      <component :is="variant === 'page' ? 'h1' : UiSheetTitle" v-else class="sr-only" tabindex="-1">{{
        t('task.detail.label')
      }}</component>
    </header>
    <ViewState
      size="page"
      shape="detail"
      :status="status"
      :error="status === 'error' ? taskQuery.error.value : undefined"
      :can-retry="!missing"
      @retry="taskQuery.refetch()"
    >
      <div v-if="task" class="flex min-w-0 flex-col gap-5">
        <RespondForm
          v-if="shown"
          :key="task.id"
          :task-id="task.id"
          :request="shown.request"
          :description="shown.description"
          :step-key="task.step_key"
          :changed="changed"
          :level="level"
          :canceling-outcomes="cancelingOutcomes"
          @show-new="loadNewVersion"
          @responded="respondedTo"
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

        <section
          v-if="proposals.items.value.length > 0"
          class="flex min-w-0 flex-col gap-3"
          :aria-label="t('orchestrator.proposals')"
        >
          <component :is="level" class="text-sm font-semibold">
            {{ t('orchestrator.proposals') }}
          </component>
          <OrchestratorEntries
            :entries="proposals.items.value"
            :answerable="changed ? null : (shown?.request.id ?? null)"
          />
        </section>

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

        <TaskHistory
          v-if="workflow.data.value"
          :task="task"
          :steps="workflow.data.value.steps"
          :sessions="sessions.data.value ?? null"
          :terminal="terminalLink"
          :level="level"
          :class="divided"
        />

        <dl
          class="grid grid-cols-[minmax(6rem,9.5rem)_minmax(0,1fr)] gap-x-3 gap-y-2 text-sm"
          :class="divided"
          data-testid="task-facts"
        >
          <dt class="text-muted-foreground">{{ t('task.field.branch') }}</dt>
          <dd class="break-all">{{ task.branch }}</dd>
          <dt class="text-muted-foreground">{{ t('task.usage.title') }}</dt>
          <dd class="tabular-nums" data-testid="task-tokens">
            {{
              usedTokens === null
                ? t('runners.metrics.unknown')
                : t('task.usage.short', { tokens: format.compact(usedTokens) }, usedTokens)
            }}
          </dd>
          <dt v-if="showsWaits" class="text-muted-foreground">{{ t('task.field.waitsFor') }}</dt>
          <dd v-if="showsWaits" class="flex min-w-0 flex-col gap-1 wrap-anywhere" data-testid="task-waits">
            <span v-if="!waitsForSomething">{{ t('task.waitsForNothing') }}</span>
            <NuxtLink
              v-for="link in openLinks"
              :key="link.id"
              :to="localePath(`/tasks/${link.id}`)"
              class="text-primary underline underline-offset-4"
              >#{{ link.number }} {{ link.title }}</NuxtLink
            >
            <span v-if="task.hold">{{ t('task.hold.heading') }}</span>
            <span v-if="waitingReason" role="status" data-testid="task-waiting-reason">{{
              waitingReason
            }}</span>
            <span v-if="blockedAccounts" role="status">{{
              t('task.waitingBlocked', { accounts: blockedAccounts })
            }}</span>
            <span v-if="repeatingChecks" role="status">{{
              t('task.repeatingChecks', { checks: repeatingChecks })
            }}</span>
            <span v-if="task.check_limited_until" role="status">{{
              t('task.checkLimited', { time: format.time(task.check_limited_until) })
            }}</span>
            <span v-if="task.merge_held_since" role="status">
              {{ t('task.mergeHeld', { time: format.dateTime(task.merge_held_since) }) }}
              <NuxtLink :to="localePath('/projects')" class="text-primary underline underline-offset-4">{{
                t('task.mergeHeldProject')
              }}</NuxtLink>
            </span>
          </dd>
        </dl>

        <DisclosureSection
          v-model:open="describing"
          :title="t('task.field.description')"
          :level="level"
          :class="divided"
        >
          <MarkdownText v-if="description" :source="description" />
          <p v-else class="text-sm text-muted-foreground">{{ t('task.detail.noDescription') }}</p>
        </DisclosureSection>

        <div
          class="flex flex-wrap items-center gap-x-4 gap-y-1 [&_[data-variant=ghost]]:-mx-2 [&_[data-variant=ghost]]:px-2 [&_[data-variant=ghost]]:font-semibold [&_button]:max-w-full"
          :class="divided"
          role="group"
          :aria-label="t('task.detail.actions')"
          data-testid="task-handy"
        >
          <TaskActions :key="`handy-${task.id}`" :task="task" :workflow="workflow.data.value" group="handy" />
          <UiDropdownMenu>
            <UiDropdownMenuTrigger as-child>
              <UiButton variant="ghost" size="sm" class="text-muted-foreground">{{
                t('task.priorityChange')
              }}</UiButton>
            </UiDropdownMenuTrigger>
            <UiDropdownMenuContent align="start">
              <UiDropdownMenuRadioGroup v-model="priorityModel">
                <UiDropdownMenuRadioItem v-for="priority in priorities" :key="priority" :value="priority">{{
                  label('task.priority', priority)
                }}</UiDropdownMenuRadioItem>
              </UiDropdownMenuRadioGroup>
            </UiDropdownMenuContent>
          </UiDropdownMenu>
          <UiButton
            v-if="variant === 'panel'"
            variant="ghost"
            size="sm"
            class="text-muted-foreground"
            :aria-expanded="more"
            :aria-controls="more ? moreId : undefined"
            @click="more = !more"
          >
            {{ t('task.detail.more') }}
            <ChevronDown :class="more ? 'rotate-180' : ''" aria-hidden="true" />
          </UiButton>
        </div>

        <div v-if="more" :id="moreId" class="flex min-w-0 flex-col gap-6" data-testid="task-more">
          <div class="flex flex-wrap gap-2">
            <UiButton v-if="variant === 'panel'" as-child variant="outline" size="sm">
              <NuxtLink :to="localePath(`/tasks/${task.id}`)"
                ><Maximize2 />{{ t('task.detail.openFull') }}</NuxtLink
              >
            </UiButton>
            <UiButton variant="outline" size="sm" @click="editing = true"
              ><Pencil />{{ t('task.edit.open') }}</UiButton
            >
            <TaskActions
              :key="`more-${task.id}`"
              :task="task"
              :workflow="workflow.data.value"
              group="more"
              class="contents"
            />
          </div>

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
            <template v-if="place">
              <dt class="text-muted-foreground">{{ t('task.field.priority') }}</dt>
              <dd data-testid="task-place">{{ place }}</dd>
            </template>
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
              <span v-if="task.released_in">{{
                t('releases.releasedIn', { version: task.released_in })
              }}</span>
              <NuxtLink
                v-if="shownRelease"
                :to="releaseLink"
                class="text-primary underline underline-offset-4"
              >
                {{ t('releases.openRelease') }}
              </NuxtLink>
            </dd>
            <dt class="text-muted-foreground">{{ t('task.field.askLevel') }}</dt>
            <dd>{{ label('task.askLevel', task.ask_level) }}</dd>
            <dt class="text-muted-foreground">{{ t('task.field.updated') }}</dt>
            <dd>{{ format.dateTime(task.updated_at) }}</dd>
          </dl>

          <TaskHandover :task="task" :level="level" />
          <TaskDependencies :key="`dependencies-${task.id}`" :task="task" :level="level" />
          <TaskReports :task="task" :level="level" />
          <TaskRounds
            :key="`rounds-${task.id}`"
            :task-id="task.id"
            :level="level"
            @show="revealed = { id: $event }"
          />
          <UiSeparator />
          <TaskOpinions :key="`opinions-${task.id}`" :task-id="task.id" :level="level" />
          <UiSeparator />
          <TaskUsage :task-id="task.id" :limits="task.limits_effective" :level="level" />
          <UiSeparator />
          <TaskComments :task-id="task.id" :level="level" :reveal="revealed" />
        </div>

        <EditTaskDialog :key="`edit-${task.id}`" v-model:open="editing" :task="task" @saved="edited" />
      </div>
    </ViewState>
  </section>
</template>
