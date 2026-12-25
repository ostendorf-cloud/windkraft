<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One message of the conversation with its questions, cards and what came of it. All its text is
// untrusted and shows as text or as safe Markdown.
const props = defineProps<{
  message: Schemas['OrchestratorMessage']
  /** False with the orchestrator off: nobody would read a correction. */
  correctable: boolean
}>()
const emit = defineEmits<{ takeBack: [entry: Schemas['OrchestratorLogEntry']] }>()

const { t } = useI18n()
const format = useFormat()
const notify = useNotify()
const chat = useChatMutations()
const id = useId()

const whole = ref(false)
const full = useOrchestratorMessageQuery(() => (whole.value ? props.message.id : null))
const text = computed(() => full.data.value?.body ?? props.message.body)
const cut = computed(() => props.message.truncated && !full.data.value)

const person = computed(() => props.message.author === 'person')
const author = computed(() =>
  person.value
    ? (props.message.user?.name ?? props.message.user?.github_login ?? t('chat.message.person'))
    : t('orchestrator.name'),
)

const correcting = ref(false)
const correction = ref('')
async function sendCorrection() {
  if (!canSend(correction.value, chat.post.asyncStatus.value === 'loading')) return
  try {
    await chat.post.mutateAsync({ body: correction.value.trim(), corrects_id: props.message.id })
    correction.value = ''
    correcting.value = false
  } catch (error) {
    notify.failure(error)
  }
}
function onKeydown(event: KeyboardEvent) {
  if (isSendShortcut(event)) {
    event.preventDefault()
    void sendCorrection()
  }
}
</script>

<template>
  <article
    class="flex min-w-0 flex-col gap-3 rounded-lg border p-4 text-sm"
    :class="{ 'bg-muted/50': person }"
    :aria-labelledby="`${id}-author`"
  >
    <header class="flex flex-wrap items-baseline gap-x-2">
      <h3 :id="`${id}-author`" class="min-w-0 font-medium wrap-anywhere">{{ author }}</h3>
      <time :datetime="message.created_at" class="text-xs text-muted-foreground">
        {{ format.time(message.created_at) }}
      </time>
      <span v-if="message.corrects_id" class="text-xs text-muted-foreground">
        {{ t('chat.message.corrects') }}
      </span>
    </header>
    <!-- What a person pasted keeps its lines. -->
    <p v-if="person" class="whitespace-pre-wrap wrap-anywhere">{{ text }}</p>
    <MarkdownText v-else :source="text" class="min-w-0 wrap-anywhere" />
    <ChatFiles v-if="message.files.length > 0" :files="message.files" />
    <div v-if="cut" class="flex flex-wrap items-center gap-2">
      <span class="text-muted-foreground">
        {{ t('chat.message.cut', { count: format.number(message.length) }) }}
      </span>
      <UiButton variant="outline" size="sm" :disabled="full.isLoading.value" @click="whole = true">
        {{ t('chat.message.showAll') }}
      </UiButton>
      <span v-if="full.status.value === 'error'" role="alert" class="text-destructive">
        {{ t(describeFailure(full.error.value).messageKey) }}
      </span>
    </div>
    <ChatQuestion v-for="question in message.questions" :key="question.id" :question="question" />
    <ChatOutcome
      v-if="message.actions.length > 0"
      :actions="message.actions"
      @take-back="emit('takeBack', $event)"
    />
    <div v-if="person && correctable" class="flex flex-col items-start gap-2">
      <UiButton
        variant="ghost"
        size="sm"
        :aria-expanded="correcting"
        :aria-controls="`${id}-correct`"
        @click="correcting = !correcting"
      >
        {{ t('chat.message.what') }}
      </UiButton>
      <form
        v-if="correcting"
        :id="`${id}-correct`"
        class="flex w-full flex-col items-start gap-2"
        @submit.prevent="sendCorrection"
      >
        <UiTextarea
          v-model="correction"
          rows="2"
          class="max-h-60"
          :maxlength="messageMaxLength"
          :aria-label="t('chat.message.what')"
          @keydown="onKeydown"
        />
        <UiButton
          type="submit"
          size="sm"
          :disabled="!canSend(correction, chat.post.asyncStatus.value === 'loading')"
        >
          {{ t('chat.field.send') }}
        </UiButton>
      </form>
    </div>
  </article>
</template>
