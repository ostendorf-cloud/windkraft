<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The bundled questions of the open round. The round number goes with the answers. When the round
// changed in the meantime the server answers `conflict`: the initiative is read again and the
// person keeps what they typed.
const props = defineProps<{ initiativeId: string; round: Schemas['Round'] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useInitiativeMutations()

const answers = ref<Record<string, AnswerValue>>({})
const errors = ref<Record<string, string>>({})
const failure = ref<string | null>(null)
const conflict = ref(false)
const busy = ref(false)
const form = ref<HTMLElement | null>(null)

watch(
  () => props.round.number,
  () => {
    errors.value = {}
    if (conflict.value) return
    answers.value = {}
  },
)

async function focusInvalid() {
  await nextTick()
  form.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
}

async function send(decideAll: boolean) {
  failure.value = null
  conflict.value = false
  errors.value = validateAnswers(props.round.questions, answers.value, decideAll)
  if (Object.keys(errors.value).length > 0) {
    await focusInvalid()
    return
  }
  busy.value = true
  try {
    await mutations.answer.mutateAsync({
      id: props.initiativeId,
      answers: buildAnswerRound(props.round, answers.value, decideAll),
    })
    notify.success(t('initiatives.form.done'))
    answers.value = {}
  } catch (error) {
    const result = describeFailure(error)
    if (result.code === 'conflict') {
      conflict.value = true
    } else {
      failure.value = failureText(error, t)
      await focusInvalid()
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiCard>
    <UiCardHeader>
      <h2 class="leading-none font-semibold">{{ t('initiatives.form.title') }}</h2>
      <UiCardDescription>{{ t('initiatives.form.description') }}</UiCardDescription>
    </UiCardHeader>
    <UiCardContent>
      <form ref="form" novalidate class="flex flex-col gap-4" @submit.prevent>
        <UiAlert v-if="conflict" role="alert">
          <CircleAlert />
          <UiAlertDescription>{{ t('initiatives.conflict') }}</UiAlertDescription>
        </UiAlert>
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>
        <QuestionFields v-model="answers" v-model:errors="errors" :questions="round.questions" />
        <div class="flex flex-wrap gap-3">
          <UiButton type="button" class="min-h-11" :disabled="busy" @click="send(false)">
            {{ t('initiatives.form.send') }}
          </UiButton>
          <UiButton
            type="button"
            variant="outline"
            class="h-auto min-h-11 max-w-full whitespace-normal"
            :disabled="busy"
            @click="send(true)"
          >
            {{ t('initiatives.form.decideAll') }}
          </UiButton>
        </div>
      </form>
    </UiCardContent>
  </UiCard>
</template>
