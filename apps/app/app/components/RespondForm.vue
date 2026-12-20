<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, Check, X } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The answer to the human step a task waits on, built from its pending request: an approval,
// a form with questions, or an action to confirm. The request ID goes with the answer. When
// the task moved on in the meantime, the server answers `conflict`: the task is read again.
const props = withDefaults(
  defineProps<{ taskId: string; request: Schemas['HumanRequest']; level?: 'h2' | 'h3' }>(),
  { level: 'h3' },
)
const emit = defineEmits<{ responded: [] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useTaskMutations()

const comment = ref('')
const answers = ref<Record<string, AnswerValue>>({})
const errors = ref<RespondErrors>({ answers: {} })
const failure = ref<string | null>(null)
const conflict = ref(false)
const busy = ref(false)
const form = ref<HTMLElement | null>(null)

const questions = computed(() => props.request.questions ?? [])
const recommended = computed(() => recommendedAnswers(questions.value))
const hasRecommendations = computed(() => Object.keys(recommended.value).length > 0)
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
  },
)

function valueOf(id: string): AnswerValue {
  return answers.value[id] ?? { text: '', selected: [] }
}

const decided = (id: string) => answers.value[id]?.decide === true

// "Decide yourself" leaves the question to the agent. The inputs of the question are cleared
// while it is on, and the question no longer needs an answer.
function setDecide(id: string, on: boolean | 'indeterminate') {
  answers.value[id] = { text: '', selected: [], ...(on === true ? { decide: true } : {}) }
  errors.value.answers = Object.fromEntries(
    Object.entries(errors.value.answers).filter(([question]) => question !== id),
  )
}

function setText(id: string, text: string) {
  answers.value[id] = { ...valueOf(id), text }
}

function setSingle(id: string, label: string) {
  answers.value[id] = { ...valueOf(id), selected: [label] }
}

function toggle(id: string, label: string, on: boolean | 'indeterminate') {
  const rest = valueOf(id).selected.filter((item) => item !== label)
  answers.value[id] = { ...valueOf(id), selected: on === true ? [...rest, label] : rest }
}

// A recommendation sets what the question needs, and keeps the note of a choice question.
function useRecommendation(id: string) {
  const value = recommended.value[id]
  if (value !== undefined) answers.value[id] = { ...value, text: value.text || valueOf(id).text }
}

function useAllRecommendations() {
  answers.value = { ...answers.value, ...recommended.value }
}

// With `decideAll` every question without an answer is left to the agent. The answers given so
// far stay as they are.
async function send(outcome: string, decideAll = false) {
  failure.value = null
  conflict.value = false
  const input = { request: props.request, outcome, comment: comment.value, answers: answers.value, decideAll }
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
          <div v-if="hasRecommendations">
            <UiButton type="button" variant="outline" size="sm" @click="useAllRecommendations">
              {{ t('respond.useAll') }}
            </UiButton>
          </div>
          <UiFieldGroup>
            <template v-for="question in questions" :key="question.id">
              <UiField v-if="questionKind(question) === 'text'" :data-invalid="!!errors.answers[question.id]">
                <UiFieldLabel :for="`answer-${question.id}`">{{ question.title }}</UiFieldLabel>
                <MarkdownText :source="question.body" />
                <QuestionRecommendation
                  v-if="question.recommended"
                  :text="question.recommended"
                  @use="useRecommendation(question.id)"
                />
                <UiTextarea
                  :id="`answer-${question.id}`"
                  :model-value="valueOf(question.id).text"
                  rows="3"
                  :maxlength="answerMaxLength"
                  :disabled="decided(question.id)"
                  aria-required="true"
                  :aria-invalid="!!errors.answers[question.id]"
                  :aria-describedby="errors.answers[question.id] ? `answer-${question.id}-error` : undefined"
                  @update:model-value="setText(question.id, String($event ?? ''))"
                />
                <UiFieldError
                  :id="`answer-${question.id}-error`"
                  :errors="errors.answers[question.id] ? [t(errors.answers[question.id] ?? '')] : []"
                />
                <UiField orientation="horizontal">
                  <UiCheckbox
                    :id="`answer-${question.id}-decide`"
                    :model-value="decided(question.id)"
                    @update:model-value="setDecide(question.id, $event)"
                  />
                  <UiFieldContent>
                    <UiFieldLabel :for="`answer-${question.id}-decide`">{{
                      t('respond.decideYourself')
                    }}</UiFieldLabel>
                    <UiFieldDescription>{{ t('respond.decideYourselfHint') }}</UiFieldDescription>
                  </UiFieldContent>
                </UiField>
              </UiField>
              <UiFieldSet v-else :data-invalid="!!errors.answers[question.id]">
                <UiFieldLegend variant="label">{{ question.title }}</UiFieldLegend>
                <MarkdownText :source="question.body" />
                <QuestionRecommendation
                  v-if="question.recommended || question.recommended_options?.length"
                  :text="question.recommended ?? (question.recommended_options ?? []).join(', ')"
                  @use="useRecommendation(question.id)"
                />
                <UiRadioGroup
                  v-if="questionKind(question) === 'single'"
                  :model-value="valueOf(question.id).selected[0] ?? ''"
                  :disabled="decided(question.id)"
                  :aria-describedby="errors.answers[question.id] ? `answer-${question.id}-error` : undefined"
                  @update:model-value="setSingle(question.id, String($event))"
                >
                  <UiField
                    v-for="(option, index) in question.options ?? []"
                    :key="option.label"
                    orientation="horizontal"
                  >
                    <UiRadioGroupItem
                      :id="`answer-${question.id}-${index}`"
                      :value="option.label"
                      :aria-invalid="!!errors.answers[question.id]"
                    />
                    <UiFieldContent>
                      <UiFieldLabel :for="`answer-${question.id}-${index}`">
                        {{ option.label }}
                        <UiBadge
                          v-if="question.recommended_options?.includes(option.label)"
                          variant="secondary"
                        >
                          {{ t('respond.recommendedBadge') }}
                        </UiBadge>
                      </UiFieldLabel>
                      <UiFieldDescription v-if="option.description">{{
                        option.description
                      }}</UiFieldDescription>
                    </UiFieldContent>
                  </UiField>
                </UiRadioGroup>
                <div v-else class="grid gap-3">
                  <UiField
                    v-for="(option, index) in question.options ?? []"
                    :key="option.label"
                    orientation="horizontal"
                  >
                    <UiCheckbox
                      :id="`answer-${question.id}-${index}`"
                      :model-value="valueOf(question.id).selected.includes(option.label)"
                      :disabled="decided(question.id)"
                      :aria-invalid="!!errors.answers[question.id]"
                      :aria-describedby="
                        errors.answers[question.id] ? `answer-${question.id}-error` : undefined
                      "
                      @update:model-value="toggle(question.id, option.label, $event)"
                    />
                    <UiFieldContent>
                      <UiFieldLabel :for="`answer-${question.id}-${index}`">
                        {{ option.label }}
                        <UiBadge
                          v-if="question.recommended_options?.includes(option.label)"
                          variant="secondary"
                        >
                          {{ t('respond.recommendedBadge') }}
                        </UiBadge>
                      </UiFieldLabel>
                      <UiFieldDescription v-if="option.description">{{
                        option.description
                      }}</UiFieldDescription>
                    </UiFieldContent>
                  </UiField>
                </div>
                <UiFieldError
                  :id="`answer-${question.id}-error`"
                  :errors="errors.answers[question.id] ? [t(errors.answers[question.id] ?? '')] : []"
                />
                <UiField>
                  <UiFieldLabel :for="`answer-${question.id}-note`">{{ t('respond.note') }}</UiFieldLabel>
                  <UiTextarea
                    :id="`answer-${question.id}-note`"
                    :model-value="valueOf(question.id).text"
                    rows="2"
                    :maxlength="answerMaxLength"
                    :disabled="decided(question.id)"
                    @update:model-value="setText(question.id, String($event ?? ''))"
                  />
                </UiField>
                <UiField orientation="horizontal">
                  <UiCheckbox
                    :id="`answer-${question.id}-decide`"
                    :model-value="decided(question.id)"
                    @update:model-value="setDecide(question.id, $event)"
                  />
                  <UiFieldContent>
                    <UiFieldLabel :for="`answer-${question.id}-decide`">{{
                      t('respond.decideYourself')
                    }}</UiFieldLabel>
                    <UiFieldDescription>{{ t('respond.decideYourselfHint') }}</UiFieldDescription>
                  </UiFieldContent>
                </UiField>
              </UiFieldSet>
            </template>
          </UiFieldGroup>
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
