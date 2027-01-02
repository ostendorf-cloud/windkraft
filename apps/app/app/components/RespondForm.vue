<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronRight, CircleAlert, GitMerge, RefreshCw } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The answer to the human step a task waits on, built from its pending request: an approval,
// a form with questions, or an action to confirm. The request ID goes with the answer. When
// the task moved on in the meantime, the server answers `conflict`: the task is read again.
// With `changed` the request shown is not the current one any more: no button answers until the
// person loads the new version. The text to decide on is the one of the same version: a short part of it, and
// all of it after one click.
const props = withDefaults(
  defineProps<{
    taskId: string
    request: Schemas['HumanRequest']
    /** The description the person was shown with the request. */
    description: string
    stepKey?: string | null
    changed?: boolean
    level?: 'h2' | 'h3'
    /** The outcomes that cancel a task an agent filed: with one of them the person may say why. */
    cancelingOutcomes?: readonly string[]
  }>(),
  { stepKey: null, changed: false, level: 'h3', cancelingOutcomes: () => [] },
)
const emit = defineEmits<{ responded: [requestId: string]; showNew: [] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useTaskMutations()

const comment = ref('')
const answers = ref<Record<string, AnswerValue>>({})
const errors = ref<RespondErrors>({ answers: {} })
const failure = ref<string | null>(null)
const cancelReason = ref<Schemas['CancelReason'] | ''>('')
const conflict = ref(false)
const busy = ref(false)
const form = ref<HTMLElement | null>(null)

const questions = computed(() => props.request.questions ?? [])
const heading = computed(() => {
  const { key, count } = requestAction(
    props.stepKey,
    props.request.kind,
    props.request.kind === 'answers' ? questions.value.length : null,
  )
  return count === null ? t(key) : t(key, { count }, count)
})
const excerpt = computed(() => excerptOf(props.description))
const plan = computed(() => props.request.kind === 'approval' && props.stepKey === 'plan_approval')
// The plan names tasks that overlap with this one. It shows above the plan a person decides on.
const overlap = computed(() => overlapOf(props.description))
const commentLabel = computed(() =>
  props.request.kind === 'approval' ? t('respond.commentApproval') : t('respond.comment'),
)
const reading = ref(false)
// The button opens the whole text, and the instruction of an approval with it. Without the button the
// instruction always shows.
const expandable = computed(
  () => !!props.description && (!excerpt.value.whole || props.request.kind !== 'approval'),
)
const textId = useId()
const can = (outcome: string) => pickOutcome(props.request, outcome) !== null

// Another request starts with empty answers, so that none lands on another question. The
// comment stays: the words are still the person's.
watch(
  () => props.request.id,
  () => {
    errors.value = { answers: {} }
    failure.value = null
    conflict.value = false
    answers.value = {}
    cancelReason.value = ''
    reading.value = false
  },
)

// With `decideAll` every question without an answer is left to the agent. The answers given so
// far stay as they are.
async function send(outcome: string, decideAll = false) {
  if (busy.value) return
  failure.value = null
  conflict.value = false
  if (props.changed) return
  const input = {
    request: props.request,
    outcome,
    comment: comment.value,
    answers: answers.value,
    decideAll,
    cancelReason: props.cancelingOutcomes.includes(outcome) ? cancelReason.value : ('' as const),
  }
  errors.value = validateRespond(input)
  if (hasRespondErrors(errors.value)) {
    await nextTick()
    form.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  busy.value = true
  try {
    await mutations.respond.mutateAsync({ id: props.taskId, response: buildRespond(input) })
    notify.success(t('respond.done'))
    comment.value = ''
    answers.value = {}
    emit('responded', input.request.id)
  } catch (error) {
    const result = describeFailure(error)
    if (result.code === 'conflict') {
      // The task changed. The reads that end the mutation load it again.
      conflict.value = true
    } else {
      failure.value = failureText(error, t)
      errors.value = respondErrorsFromServer(result.fields, questions.value)
      await nextTick()
      form.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section
    class="rounded-xl border border-primary/40 bg-primary/10 px-4.5 py-4"
    :aria-label="heading"
    data-testid="respond"
  >
    <component :is="level" class="text-[17px] leading-snug font-semibold text-primary">{{
      heading
    }}</component>
    <p
      v-if="request.instruction && (request.kind !== 'approval' || reading || !expandable)"
      class="mt-1.5 text-sm wrap-anywhere"
      :class="request.kind === 'action' ? '' : 'text-muted-foreground'"
    >
      {{ request.instruction }}
    </p>
    <UiAlert v-if="overlap" role="note" class="my-3 bg-card">
      <GitMerge />
      <UiAlertTitle>{{ t('task.detail.overlap') }}</UiAlertTitle>
      <UiAlertDescription class="min-w-0 wrap-anywhere">
        <MarkdownText :source="overlap" />
      </UiAlertDescription>
    </UiAlert>
    <div :id="textId" class="mt-1.5 min-w-0 text-sm" data-testid="respond-text">
      <template v-if="reading">
        <MarkdownText :source="description" class="max-h-none" />
      </template>
      <MarkdownText v-else-if="request.kind === 'approval' && excerpt.text" :source="excerpt.text" />
    </div>
    <button
      v-if="expandable"
      type="button"
      class="mt-3 inline-flex min-h-6 items-center gap-1 rounded-sm text-sm text-primary outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
      :aria-expanded="reading"
      :aria-controls="textId"
      @click="reading = !reading"
    >
      {{ reading ? t('respond.readLess') : plan ? t('respond.readPlan') : t('respond.readDescription') }}
      <ChevronRight class="size-3.5" :class="reading ? '-rotate-90' : ''" aria-hidden="true" />
    </button>
    <form ref="form" novalidate class="mt-3.5 flex flex-col gap-4" @submit.prevent>
      <UiAlert v-if="conflict" role="alert">
        <CircleAlert />
        <UiAlertDescription>{{ t('respond.conflict') }}</UiAlertDescription>
      </UiAlert>
      <UiAlert v-if="changed" role="alert">
        <CircleAlert />
        <UiAlertDescription>
          <p>{{ t('respond.changed') }}</p>
          <UiButton type="button" variant="outline" size="sm" class="mt-3" @click="emit('showNew')">
            <RefreshCw />
            {{ t('respond.showNew') }}
          </UiButton>
        </UiAlertDescription>
      </UiAlert>
      <UiAlert v-if="failure" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
      </UiAlert>

      <template v-if="request.kind === 'answers'">
        <QuestionFields
          :key="request.id"
          v-model="answers"
          v-model:errors="errors.answers"
          :questions="questions"
        />
      </template>

      <UiField v-if="request.kind !== 'action'" :data-invalid="!!errors.comment">
        <UiFieldLabel for="respond-comment" class="sr-only">{{ commentLabel }}</UiFieldLabel>
        <UiTextarea
          id="respond-comment"
          v-model="comment"
          rows="1"
          class="min-h-10 bg-card dark:bg-background/40"
          :placeholder="commentLabel"
          :maxlength="commentMaxLength"
          :aria-invalid="!!errors.comment"
          :aria-describedby="errors.comment ? 'respond-comment-error' : undefined"
        />
        <UiFieldError id="respond-comment-error" :errors="errors.comment ? [t(errors.comment)] : []" />
      </UiField>

      <CancelReasonField
        v-if="cancelingOutcomes.length > 0"
        v-model="cancelReason"
        :label="t('respond.cancelReason')"
      />

      <div class="flex flex-wrap gap-2.5">
        <PendingButton
          v-if="request.kind === 'approval' && can('approve')"
          type="button"
          :pending="busy"
          :disabled="changed"
          @click="send('approve')"
        >
          {{ t('respond.approve') }}
        </PendingButton>
        <PendingButton
          v-if="request.kind === 'approval' && can('reject')"
          type="button"
          variant="outline"
          :pending="busy"
          :disabled="changed"
          @click="send('reject')"
        >
          {{ t('respond.reject') }}
        </PendingButton>
        <PendingButton
          v-if="request.kind === 'answers' && can('answered')"
          type="button"
          :pending="busy"
          :disabled="changed"
          @click="send('answered')"
        >
          {{ t('respond.send') }}
        </PendingButton>
        <PendingButton
          v-if="request.kind === 'answers' && can('answered')"
          type="button"
          variant="outline"
          class="h-auto min-h-9 max-w-full py-1.5 whitespace-normal"
          :pending="busy"
          :disabled="changed"
          @click="send('answered', true)"
        >
          {{ t('respond.decideAll') }}
        </PendingButton>
        <PendingButton
          v-if="request.kind === 'action' && can('done')"
          type="button"
          :pending="busy"
          :disabled="changed"
          @click="send('done')"
        >
          {{ t('respond.actionDone') }}
        </PendingButton>
      </div>
    </form>
  </section>
</template>
