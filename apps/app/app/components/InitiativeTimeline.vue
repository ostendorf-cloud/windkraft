<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The conversation of an initiative: the rounds in order, oldest first. A round of questions shows
// each question with the answer. A concept round shows its version and the change request. The
// round that still waits for an answer is not shown here: the form shows it.
const props = defineProps<{ rounds: readonly Schemas['Round'][] }>()
const { t } = useI18n()
const format = useFormat()

const shown = computed(() =>
  props.rounds.filter((round) => round.questions.length === 0 || round.answered_at !== null),
)
</script>

<template>
  <section v-if="shown.length > 0" class="flex flex-col gap-3" :aria-label="t('initiatives.timeline')">
    <h2 class="text-lg font-semibold">{{ t('initiatives.timeline') }}</h2>
    <ol class="flex flex-col gap-3">
      <li v-for="round in shown" :key="round.number">
        <UiCard>
          <UiCardHeader>
            <h3 class="leading-none font-semibold">
              <template v-if="round.concept_version !== null">{{
                t('initiatives.conceptVersion', { version: round.concept_version })
              }}</template>
              <template v-else>{{ t('initiatives.questionsRound') }}</template>
            </h3>
            <UiCardDescription>
              {{ t('initiatives.round', { number: round.number }) }} · {{ format.dateTime(round.created_at) }}
            </UiCardDescription>
          </UiCardHeader>
          <UiCardContent class="flex flex-col gap-4 break-words">
            <div v-for="question in round.questions" :key="question.id" class="flex flex-col gap-1">
              <p class="font-medium">{{ question.title }}</p>
              <p v-if="question.decide_yourself" class="text-muted-foreground">
                {{ t('initiatives.leftToAgent') }}
              </p>
              <template v-else>
                <ul v-if="(question.selected ?? []).length > 0" class="list-disc pl-5">
                  <li v-for="item in question.selected ?? []" :key="item">{{ item }}</li>
                </ul>
                <p v-if="question.answer" class="whitespace-pre-wrap">{{ question.answer }}</p>
                <p
                  v-if="(question.selected ?? []).length === 0 && !question.answer"
                  class="text-muted-foreground"
                >
                  {{ t('initiatives.noAnswer') }}
                </p>
              </template>
            </div>
            <div v-if="round.change_request" class="flex flex-col gap-1">
              <p class="font-medium">{{ t('initiatives.changeRequest') }}</p>
              <p class="whitespace-pre-wrap">{{ round.change_request }}</p>
            </div>
          </UiCardContent>
        </UiCard>
      </li>
    </ol>
  </section>
</template>
