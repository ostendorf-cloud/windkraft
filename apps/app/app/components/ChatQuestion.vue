<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError, type Schemas } from '@windkraft/api-client'
import { CircleAlert, Copy } from '@lucide/vue'

// A question of the orchestrator, or a card with something only a person can do. What picking an option
// does to each task shows before the pick. All text of it is untrusted.
const props = defineProps<{ question: Schemas['OrchestratorQuestion'] }>()

const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const chat = useChatMutations()
const id = useId()

const card = computed(() => props.question.kind === 'card')
const open = computed(() => props.question.state === 'open')
// With the orchestrator off no turn reads an answer: the server takes only a pick that changes a task.
const orchestrator = useOrchestratorQuery()
const off = computed(() => orchestrator.data.value?.mode === 'off')
const busy = computed(() => chat.answer.asyncStatus.value === 'loading')
const text = ref('')
const failure = ref<string | null>(null)

async function send(answer: Schemas['OrchestratorQuestionAnswer']) {
  failure.value = null
  try {
    await chat.answer.mutateAsync({ id: props.question.id, answer })
    text.value = ''
    notify.success(t(card.value ? 'chat.card.sent' : 'chat.question.sent'))
  } catch (error) {
    // The server says why it took nothing. The input stays.
    const detail = error instanceof ApiError ? error.problem?.detail : undefined
    failure.value = [t(describeFailure(error).messageKey), detail].filter(Boolean).join(' ')
  }
}

function sendText() {
  if (canSend(text.value, busy.value)) void send({ text: text.value.trim() })
}

async function copy(command: string) {
  try {
    await navigator.clipboard.writeText(command)
    notify.success(t('chat.card.copied'))
  } catch {
    notify.error(t('chat.card.copyFailed'))
  }
}

function outcome(value: string): string {
  return value === 'approve' || value === 'reject' ? t(`chat.question.outcome.${value}`) : value
}

function answerLine(answer: Schemas['Answer']): string {
  return [...(answer.selected ?? []), answer.answer].filter(Boolean).join(', ')
}
</script>

<template>
  <section class="flex min-w-0 flex-col gap-3 rounded-md border p-3" :aria-labelledby="`${id}-title`">
    <div class="flex flex-wrap items-center gap-2">
      <h4 :id="`${id}-title`" class="min-w-0 flex-1 basis-40 font-semibold wrap-anywhere">
        {{ question.title }}
      </h4>
      <UiBadge :variant="open ? 'default' : 'secondary'">
        {{ t(`chat.question.state.${question.state}`) }}
      </UiBadge>
    </div>
    <MarkdownText v-if="question.body" :source="question.body" class="min-w-0 wrap-anywhere" />
    <ul v-if="question.tasks.length > 0" class="flex flex-col gap-1" :aria-label="t('chat.question.tasks')">
      <li v-for="task in question.tasks" :key="task.id" class="min-w-0">
        <NuxtLink
          :to="localePath(`/tasks/${task.id}`)"
          class="text-primary underline underline-offset-4 wrap-anywhere"
        >
          #{{ task.number }} {{ task.title }}
        </NuxtLink>
      </li>
    </ul>

    <template v-if="card">
      <ul v-if="question.commands.length > 0" class="flex flex-col gap-2">
        <li v-for="(command, index) in question.commands" :key="index" class="flex min-w-0 flex-col gap-1">
          <pre
            class="max-h-60 overflow-auto rounded-md bg-muted p-3 font-mono whitespace-pre-wrap wrap-anywhere"
          ><code>{{ command }}</code></pre>
          <div>
            <UiButton variant="outline" size="sm" @click="copy(command)">
              <Copy />
              {{ t('chat.card.copy') }}
            </UiButton>
          </div>
        </li>
      </ul>
      <p v-if="question.expected" class="whitespace-pre-wrap wrap-anywhere">
        <span class="font-medium">{{ t('chat.card.expected') }}</span> {{ question.expected }}
      </p>
    </template>

    <ol v-else class="flex flex-col gap-2">
      <li
        v-for="(option, index) in question.options"
        :key="index"
        class="flex min-w-0 flex-col gap-1 rounded-md border p-3"
        :class="{ 'border-primary': question.answer_option === index }"
      >
        <p class="flex flex-wrap items-center gap-2">
          <span :id="`${id}-option-${index}`" class="min-w-0 font-medium wrap-anywhere">{{
            option.label
          }}</span>
          <UiBadge v-if="question.recommended === index" variant="secondary">
            {{ t('chat.question.recommended') }}
          </UiBadge>
          <UiBadge v-if="question.answer_option === index">{{ t('chat.question.picked') }}</UiBadge>
        </p>
        <p v-if="option.description" class="text-muted-foreground wrap-anywhere">{{ option.description }}</p>
        <ul
          v-if="option.effects.length > 0"
          class="flex flex-col gap-1"
          :aria-label="t('chat.question.effects')"
        >
          <li v-for="effect in option.effects" :key="effect.task.id" class="min-w-0 wrap-anywhere">
            <span class="font-medium">#{{ effect.task.number }} {{ effect.task.title }}:</span>
            {{ outcome(effect.outcome) }}
            <span v-if="effect.comment" class="whitespace-pre-wrap">· {{ effect.comment }}</span>
            <span v-for="answer in effect.answers" :key="answer.question_id">
              · {{ answerLine(answer) }}</span
            >
            <span v-if="effect.state" class="text-muted-foreground">
              ({{ t(`chat.question.effect.${effect.state}`) }})
            </span>
          </li>
        </ul>
        <p v-else class="text-muted-foreground">{{ t('chat.question.noEffect') }}</p>
        <div v-if="open && (!off || option.effects.length > 0)">
          <UiButton
            size="sm"
            variant="outline"
            :disabled="busy"
            :aria-describedby="`${id}-option-${index}`"
            @click="send({ option: index })"
          >
            {{ t('chat.question.pick') }}
          </UiButton>
        </div>
      </li>
    </ol>

    <p v-if="open && off" class="text-muted-foreground">{{ t('chat.question.off') }}</p>
    <form v-if="open && !off" class="flex flex-col items-start gap-2" @submit.prevent="sendText">
      <TextAreaField
        v-model="text"
        class="w-full"
        :label="card ? t('chat.card.output') : t('chat.question.own')"
        :hint="card ? t('chat.card.outputHint') : t('chat.question.ownHint')"
        :maxlength="messageMaxLength"
        :rows="card ? 5 : 2"
        :mono="card"
      />
      <UiButton type="submit" size="sm" :disabled="!canSend(text, busy)">
        {{ card ? t('chat.card.send') : t('chat.question.send') }}
      </UiButton>
    </form>
    <UiAlert v-if="failure" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
    </UiAlert>
    <p v-if="question.answered_by" class="text-muted-foreground wrap-anywhere">
      {{ t('chat.question.answeredBy', { name: question.answered_by }) }}
    </p>
    <p v-if="question.closed_reason" class="text-muted-foreground wrap-anywhere">
      {{ question.closed_reason }}
    </p>
  </section>
</template>
