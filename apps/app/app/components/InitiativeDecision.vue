<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Check, CircleAlert, MessageSquareMore } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// Approve the version that is shown, or send it back with a comment. Both name the version and
// the hash of the text on the screen, so a newer version is never approved by mistake. On a phone
// the buttons sit in a bar at the bottom that stays in view.
const props = defineProps<{ initiativeId: string; concept: Schemas['ConceptVersion'] }>()

const { t } = useI18n()
const notify = useNotify()
const mutations = useInitiativeMutations()

const failure = ref<string | null>(null)
const conflict = ref(false)
const busy = ref(false)

const asking = ref(false)
const comment = ref('')
const commentError = ref<string | undefined>()
const dialog = ref<{ focusInvalid: () => void } | null>(null)

function failed(error: unknown): boolean {
  if (describeFailure(error).code === 'conflict') {
    // The reads that end the mutation load the newer version. Typed text stays.
    conflict.value = true
    asking.value = false
    return true
  }
  failure.value = failureText(error, t)
  return false
}

async function approve() {
  failure.value = null
  conflict.value = false
  busy.value = true
  try {
    await mutations.approve.mutateAsync({
      id: props.initiativeId,
      version: props.concept.version,
      sha256: props.concept.sha256,
    })
    notify.success(t('initiatives.approve.done'))
  } catch (error) {
    failed(error)
  } finally {
    busy.value = false
  }
}

async function requestChanges() {
  failure.value = null
  conflict.value = false
  const error = validateChangeRequest(comment.value)
  commentError.value = error ?? undefined
  if (error) {
    dialog.value?.focusInvalid()
    return
  }
  busy.value = true
  try {
    await mutations.requestChanges.mutateAsync({
      id: props.initiativeId,
      version: props.concept.version,
      comment: comment.value.trim(),
    })
    asking.value = false
    comment.value = ''
    notify.success(t('initiatives.changes.done'))
  } catch (e) {
    failed(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section
    class="sticky bottom-0 z-10 -mx-4 flex flex-col gap-3 border-t bg-background p-4 md:mx-0 md:rounded-lg md:border"
    :aria-label="t('initiatives.actions')"
  >
    <UiAlert v-if="conflict" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ t('initiatives.conflict') }}</UiAlertDescription>
    </UiAlert>
    <UiAlert v-if="failure" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ failure }}</UiAlertDescription>
    </UiAlert>
    <div class="flex flex-wrap gap-3">
      <UiButton type="button" class="min-h-11 flex-1 md:flex-none" :disabled="busy" @click="approve">
        <Check />
        {{ t('initiatives.approve.button', { version: concept.version }) }}
      </UiButton>
      <UiButton
        type="button"
        variant="outline"
        class="min-h-11 flex-1 md:flex-none"
        :disabled="busy"
        @click="asking = true"
      >
        <MessageSquareMore />
        {{ t('initiatives.changes.button') }}
      </UiButton>
    </div>
    <FormDialog
      ref="dialog"
      v-model:open="asking"
      :title="t('initiatives.changes.title', { version: concept.version })"
      :description="t('initiatives.changes.description')"
      :submit-label="t('initiatives.changes.submit')"
      :busy="busy"
      :failure="failure"
      @submit="requestChanges"
    >
      <TextAreaField
        v-model="comment"
        :label="t('initiatives.changes.comment')"
        :maxlength="commentMaxLength"
        :rows="5"
        :error="commentError"
        required
      />
    </FormDialog>
  </section>
</template>
