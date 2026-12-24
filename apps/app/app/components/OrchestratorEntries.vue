<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError, type Schemas } from '@windkraft/api-client'

// Entries of the log of the orchestrator with what a person can do with them, and the dialogs of
// those decisions. The page of the orchestrator, the inbox and a task use it.
defineProps<{ entries: Schemas['OrchestratorLogEntry'][] }>()
/** A proposal was accepted or declined. */
const emit = defineEmits<{ decided: [] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useOrchestratorMutations()

const busy = ref(false)

/** Sends a decision. A refusal of the server says why, and the list is read again. */
async function send(action: () => Promise<unknown>, done: string): Promise<string | null> {
  busy.value = true
  try {
    await action()
    notify.success(done)
    return null
  } catch (failure) {
    if (failure instanceof ApiError && failure.code === 'forbidden') return t('orchestrator.entry.never')
    return failureText(failure, t)
  } finally {
    busy.value = false
  }
}

type Entry = Schemas['OrchestratorLogEntry']

const accepting = ref<Entry | null>(null)
const acceptOpen = computed({
  get: () => accepting.value !== null,
  set: (value: boolean) => {
    if (!value) accepting.value = null
  },
})

async function perform(entry: Entry) {
  const failed = await send(() => mutations.accept.mutateAsync(entry.id), t('orchestrator.entry.accepted'))
  if (failed) notify.error(failed)
  else emit('decided')
}

function accept(entry: Entry) {
  if (endingOperations.includes(entry.operation)) accepting.value = entry
  else void perform(entry)
}

function confirmAccept() {
  if (accepting.value) void perform(accepting.value)
}

// Declining and taking back share a dialog with a comment.
const dialog = ref<{ entry: Entry; kind: 'decline' | 'takeBack' } | null>(null)
const comment = ref('')
const commentError = ref<string | undefined>()
const failure = ref<string | null>(null)
const form = ref<{ focusInvalid: () => void } | null>(null)
const dialogOpen = computed({
  get: () => dialog.value !== null,
  set: (value: boolean) => {
    if (!value) dialog.value = null
  },
})

function open(entry: Entry, kind: 'decline' | 'takeBack') {
  comment.value = ''
  commentError.value = undefined
  failure.value = null
  dialog.value = { entry, kind }
}

async function submit() {
  const current = dialog.value
  if (!current) return
  const takeBack = current.entry.take_back
  commentError.value = undefined
  if (current.kind === 'takeBack' && takeBack.comment_required && comment.value.trim() === '') {
    commentError.value = 'errors.field.required'
    form.value?.focusInvalid()
    return
  }
  failure.value = await send(
    () =>
      current.kind === 'decline'
        ? mutations.decline.mutateAsync({ id: current.entry.id, comment: comment.value.trim() })
        : mutations.takeBack.mutateAsync({
            id: current.entry.id,
            comment: comment.value.trim(),
            confirm: takeBack.confirm_required,
          }),
    current.kind === 'decline' ? t('orchestrator.entry.declined') : t('orchestrator.entry.takenBack'),
  )
  if (failure.value) return
  dialog.value = null
  if (current.kind === 'decline') emit('decided')
}

const description = computed(() => {
  const current = dialog.value
  if (!current) return ''
  if (current.kind === 'decline') return t('orchestrator.decline.text')
  const { operation } = current.entry
  if (current.entry.take_back.confirm_required) return t('orchestrator.takeBack.startedTask')
  if (current.entry.take_back.comment_required) return t('orchestrator.takeBack.step')
  if (operation === 'createTask') return t('orchestrator.takeBack.createdTask')
  if (operation === 'requestTaskOpinions') return t('orchestrator.takeBack.round')
  if (operation === 'cancelTask' || operation === 'respondToTask')
    return t('orchestrator.takeBack.canceledTask')
  return t('orchestrator.takeBack.values')
})
</script>

<template>
  <div v-if="entries.length > 0" class="flex min-w-0 flex-col gap-3">
    <OrchestratorEntry
      v-for="entry in entries"
      :key="entry.id"
      :entry="entry"
      :busy="busy"
      @accept="accept(entry)"
      @decline="open(entry, 'decline')"
      @take-back="open(entry, 'takeBack')"
    />
  </div>
  <ConfirmDialog
    v-model:open="acceptOpen"
    :title="t('orchestrator.accept.title')"
    :description="
      t('orchestrator.accept.text', {
        name: accepting?.task ? `#${accepting.task.number} ${accepting.task.title}` : '',
      })
    "
    :confirm-label="t('orchestrator.entry.accept')"
    :cancel-label="t('dialog.cancel')"
    :busy="busy"
    @confirm="confirmAccept"
  />
  <FormDialog
    ref="form"
    v-model:open="dialogOpen"
    :title="dialog?.kind === 'decline' ? t('orchestrator.decline.title') : t('orchestrator.takeBack.title')"
    :description="description"
    :submit-label="
      dialog?.kind === 'decline' ? t('orchestrator.entry.decline') : t('orchestrator.entry.takeBack')
    "
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <TextAreaField
      v-model="comment"
      :label="
        dialog?.entry.take_back.comment_required
          ? t('orchestrator.takeBack.comment')
          : t('orchestrator.decline.comment')
      "
      :error="commentError"
      :required="dialog?.kind === 'takeBack' && dialog.entry.take_back.comment_required"
      :maxlength="commentMaxLength"
    />
  </FormDialog>
</template>
