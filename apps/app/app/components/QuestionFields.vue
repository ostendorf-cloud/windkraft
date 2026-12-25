<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The fields of bundled questions: a text, one option, several options, each with a note, a
// recommendation and "decide yourself". Human requests of tasks
// use it. The parent owns the answers and the errors (a message key per question id), validates
// and sends them.
const props = defineProps<{ questions: readonly Schemas['Question'][] }>()
const answers = defineModel<Record<string, AnswerValue>>({ required: true })
const errors = defineModel<Record<string, string>>('errors', { default: () => ({}) })

const { t } = useI18n()

const recommended = computed(() => recommendedAnswers(props.questions))
const hasRecommendations = computed(() => Object.keys(recommended.value).length > 0)

function valueOf(id: string): AnswerValue {
  return answers.value[id] ?? { text: '', selected: [] }
}

const decided = (id: string) => answers.value[id]?.decide === true

// The errors that the checkbox of an option or of "none of these" refers to.
function describedBy(id: string, text?: string) {
  return [text, errors.value[id] ? `answer-${id}-error` : ''].filter(Boolean).join(' ') || undefined
}

// "Decide yourself" leaves the question to the agent. The inputs of the question are cleared
// while it is on, and the question no longer needs an answer.
function setDecide(id: string, on: boolean | 'indeterminate') {
  answers.value = {
    ...answers.value,
    [id]: { text: '', selected: [], ...(on === true ? { decide: true } : {}) },
  }
  errors.value = Object.fromEntries(Object.entries(errors.value).filter(([question]) => question !== id))
}

function setText(id: string, text: string) {
  answers.value = { ...answers.value, [id]: { ...valueOf(id), text } }
}

function setSingle(id: string, label: string) {
  answers.value = { ...answers.value, [id]: { ...valueOf(id), selected: [label] } }
}

// "None of these" and the options exclude each other. The note stays.
function setNone(id: string, on: boolean | 'indeterminate') {
  const { text, selected } = valueOf(id)
  answers.value = {
    ...answers.value,
    [id]: on === true ? { text, selected: [], none: true } : { text, selected },
  }
}

function toggle(id: string, label: string, on: boolean | 'indeterminate') {
  const rest = valueOf(id).selected.filter((item) => item !== label)
  answers.value = {
    ...answers.value,
    [id]: { ...valueOf(id), selected: on === true ? [...rest, label] : rest, none: false },
  }
}

// A recommendation sets what the question needs, and keeps the note of a choice question.
function useRecommendation(id: string) {
  const value = recommended.value[id]
  if (value !== undefined) {
    answers.value = { ...answers.value, [id]: { ...value, text: value.text || valueOf(id).text } }
  }
}

function useAllRecommendations() {
  answers.value = { ...answers.value, ...recommended.value }
}
</script>

<template>
  <div v-if="hasRecommendations">
    <UiButton
      type="button"
      variant="outline"
      size="sm"
      class="h-auto min-h-8 max-w-full py-1 whitespace-normal"
      @click="useAllRecommendations"
    >
      {{ t('respond.useAll') }}
    </UiButton>
  </div>
  <UiFieldGroup>
    <template v-for="question in questions" :key="question.id">
      <UiField v-if="questionKind(question) === 'text'" :data-invalid="!!errors[question.id]">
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
          :aria-invalid="!!errors[question.id]"
          :aria-describedby="errors[question.id] ? `answer-${question.id}-error` : undefined"
          @update:model-value="setText(question.id, String($event ?? ''))"
        />
        <UiFieldError
          :id="`answer-${question.id}-error`"
          :errors="errors[question.id] ? [t(errors[question.id] ?? '')] : []"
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
      <UiFieldSet v-else class="min-w-0" :data-invalid="!!errors[question.id]">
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
          :aria-describedby="errors[question.id] ? `answer-${question.id}-error` : undefined"
          @update:model-value="setSingle(question.id, String($event))"
        >
          <!-- The whole option is the label, so it can be tapped anywhere. -->
          <UiFieldLabel
            v-for="(option, index) in question.options ?? []"
            :key="option.label"
            :for="`answer-${question.id}-${index}`"
            class="min-h-11 min-w-0 cursor-pointer"
          >
            <UiField orientation="horizontal" class="min-w-0">
              <UiRadioGroupItem
                :id="`answer-${question.id}-${index}`"
                :value="option.label"
                :aria-invalid="!!errors[question.id]"
                :aria-labelledby="`answer-${question.id}-${index}-label`"
                :aria-describedby="option.description ? `answer-${question.id}-${index}-text` : undefined"
              />
              <UiFieldContent class="min-w-0 wrap-anywhere">
                <UiFieldTitle :id="`answer-${question.id}-${index}-label`" class="w-auto flex-wrap">
                  {{ option.label }}
                  <UiBadge v-if="question.recommended_options?.includes(option.label)" variant="secondary">
                    {{ t('respond.recommendedBadge') }}
                  </UiBadge>
                </UiFieldTitle>
                <UiFieldDescription v-if="option.description" :id="`answer-${question.id}-${index}-text`">{{
                  option.description
                }}</UiFieldDescription>
              </UiFieldContent>
            </UiField>
          </UiFieldLabel>
        </UiRadioGroup>
        <div v-else class="grid gap-3">
          <!-- The whole option is the label, so it can be tapped anywhere. -->
          <UiFieldLabel
            v-for="(option, index) in question.options ?? []"
            :key="option.label"
            :for="`answer-${question.id}-${index}`"
            class="min-h-11 min-w-0 cursor-pointer"
          >
            <UiField orientation="horizontal" class="min-w-0">
              <UiCheckbox
                :id="`answer-${question.id}-${index}`"
                :model-value="valueOf(question.id).selected.includes(option.label)"
                :disabled="decided(question.id)"
                :aria-invalid="!!errors[question.id]"
                :aria-labelledby="`answer-${question.id}-${index}-label`"
                :aria-describedby="
                  describedBy(
                    question.id,
                    option.description ? `answer-${question.id}-${index}-text` : undefined,
                  )
                "
                @update:model-value="toggle(question.id, option.label, $event)"
              />
              <UiFieldContent class="min-w-0 wrap-anywhere">
                <UiFieldTitle :id="`answer-${question.id}-${index}-label`" class="w-auto flex-wrap">
                  {{ option.label }}
                  <UiBadge v-if="question.recommended_options?.includes(option.label)" variant="secondary">
                    {{ t('respond.recommendedBadge') }}
                  </UiBadge>
                </UiFieldTitle>
                <UiFieldDescription v-if="option.description" :id="`answer-${question.id}-${index}-text`">{{
                  option.description
                }}</UiFieldDescription>
              </UiFieldContent>
            </UiField>
          </UiFieldLabel>
          <UiFieldLabel :for="`answer-${question.id}-none`" class="min-h-11 min-w-0 cursor-pointer">
            <UiField orientation="horizontal" class="min-w-0">
              <UiCheckbox
                :id="`answer-${question.id}-none`"
                :model-value="valueOf(question.id).none === true"
                :disabled="decided(question.id)"
                :aria-invalid="!!errors[question.id]"
                :aria-labelledby="`answer-${question.id}-none-label`"
                :aria-describedby="describedBy(question.id)"
                @update:model-value="setNone(question.id, $event)"
              />
              <UiFieldContent class="min-w-0 wrap-anywhere">
                <UiFieldTitle :id="`answer-${question.id}-none-label`" class="w-auto flex-wrap">
                  {{ t('respond.noneOfThese') }}
                </UiFieldTitle>
              </UiFieldContent>
            </UiField>
          </UiFieldLabel>
        </div>
        <UiFieldError
          :id="`answer-${question.id}-error`"
          :errors="errors[question.id] ? [t(errors[question.id] ?? '')] : []"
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
