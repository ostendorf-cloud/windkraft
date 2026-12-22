<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, Check, X } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The answer to the human step a task waits on, built from its pending request: an approval,
// a form with questions, or an action to confirm. The request ID goes with the answer. When
// the task moved on in the meantime, the server answers `conflict`: the task is read again.
const props = withDefaults(
  defineProps<{
    taskId: string
    request: Schemas['HumanRequest']
    level?: 'h2' | 'h3'
    /** The outcomes that cancel a task an agent filed: with one of them the person may say why. */
    cancelingOutcomes?: readonly string[]
  }>(),
  { level: 'h3', cancelingOutcomes: () => [] },
)
const emit = defineEmits<{ responded: [] }>()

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
const can = (outcome: string) => pickOutcome(props.request, outcome) !== null

// A new request starts with an empty form. After a conflict the person keeps what they typed:
// the request changed, the words are still theirs.
watch(
  () => props.request.id,
  () => {
    errors.value = { answers: {} }
    if (conflict.value) return
    comment.value = ''
    answers.value = {}
    cancelReason.value = ''
  },
)

// With `decideAll` every question without an answer is left to the agent. The answers given so
// far stay as they are.
async function send(outcome: string, decideAll = false) {
  failure.value = null
  conflict.value = false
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
    emit('responded')
  } catch (error) {
    const result = describeFailure(error)
    if (result.code === 'conflict') {
      // The task changed. The reads that end the mutation load it again.
      conflict.value = true
    } else {
      failure.value = t(result.messageKey)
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
  <UiCard>
    <UiCardHeader>
      <component :is="level" class="leading-none font-semibold">{{ t('respond.title') }}</component>
      <UiCardDescription v-if="request.instruction">{{ request.instruction }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <form ref="form" novalidate class="flex flex-col gap-4" @submit.prevent>
        <UiAlert v-if="conflict" role="alert">
          <CircleAlert />
          <UiAlertDescription>{{ t('respond.conflict') }}</UiAlertDescription>
        </UiAlert>
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>

        <template v-if="request.kind === 'answers'">
          <QuestionFields v-model="answers" v-model:errors="errors.answers" :questions="questions" />
        </template>

        <UiField v-if="request.kind !== 'action'" :data-invalid="!!errors.comment">
          <UiFieldLabel for="respond-comment">
            {{ request.kind === 'approval' ? t('respond.commentApproval') : t('respond.comment') }}
          </UiFieldLabel>
          <UiTextarea
            id="respond-comment"
            v-model="comment"
            rows="3"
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

        <div class="flex flex-wrap gap-3">
          <UiButton
            v-if="request.kind === 'approval' && can('approve')"
            type="button"
            :disabled="busy"
            @click="send('approve')"
          >
            <Check />
            {{ t('respond.approve') }}
          </UiButton>
          <UiButton
            v-if="request.kind === 'approval' && can('reject')"
            type="button"
            variant="outline"
            :disabled="busy"
            @click="send('reject')"
          >
            <X />
            {{ t('respond.reject') }}
          </UiButton>
          <UiButton
            v-if="request.kind === 'answers' && can('answered')"
            type="button"
            :disabled="busy"
            @click="send('answered')"
          >
            {{ t('respond.send') }}
          </UiButton>
          <UiButton
            v-if="request.kind === 'answers' && can('answered')"
            type="button"
            variant="outline"
            class="h-auto min-h-9 max-w-full py-1.5 whitespace-normal"
            :disabled="busy"
            @click="send('answered', true)"
          >
            {{ t('respond.decideAll') }}
          </UiButton>
          <UiButton
            v-if="request.kind === 'action' && can('done')"
            type="button"
            :disabled="busy"
            @click="send('done')"
          >
            <Check />
            {{ t('respond.actionDone') }}
          </UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
