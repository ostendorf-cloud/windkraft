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
const answers = ref<Record<string, string>>({})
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

function useRecommendation(id: string) {
  const text = recommended.value[id]
  if (text !== undefined) answers.value[id] = text
}

function useAllRecommendations() {
  answers.value = { ...answers.value, ...recommended.value }
}

async function send(outcome: string) {
  failure.value = null
  conflict.value = false
  const input = { request: props.request, outcome, comment: comment.value, answers: answers.value }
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
            <UiField
              v-for="question in questions"
              :key="question.id"
              :data-invalid="!!errors.answers[question.id]"
            >
              <UiFieldLabel :for="`answer-${question.id}`">{{ question.title }}</UiFieldLabel>
              <MarkdownText :source="question.body" />
              <UiItem v-if="question.recommended" variant="muted" size="sm">
                <UiItemContent>
                  <UiItemTitle>{{ t('respond.recommended') }}</UiItemTitle>
                  <UiItemDescription class="line-clamp-none whitespace-pre-wrap">
                    {{ question.recommended }}
                  </UiItemDescription>
                </UiItemContent>
                <UiItemActions>
                  <UiButton type="button" variant="outline" size="sm" @click="useRecommendation(question.id)">
                    <Check />
                    {{ t('respond.useThis') }}
                  </UiButton>
                </UiItemActions>
              </UiItem>
              <UiTextarea
                :id="`answer-${question.id}`"
                v-model="answers[question.id]"
                rows="3"
                :maxlength="answerMaxLength"
                aria-required="true"
                :aria-invalid="!!errors.answers[question.id]"
                :aria-describedby="errors.answers[question.id] ? `answer-${question.id}-error` : undefined"
              />
              <UiFieldError
                :id="`answer-${question.id}-error`"
                :errors="errors.answers[question.id] ? [t(errors.answers[question.id] ?? '')] : []"
              />
            </UiField>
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
