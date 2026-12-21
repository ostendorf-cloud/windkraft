<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Send } from '@lucide/vue'

// One field for everything: windkraft sorts the message into a task or a chat.
const { t } = useI18n()
const localePath = useLocalePath()
const notify = useNotify()
const settings = useSettingsQuery()
const post = usePostMessage()
const id = useId()

const text = ref('')
const busy = computed(() => post.asyncStatus.value === 'loading')
const disabled = computed(() => settings.status.value === 'success' && fieldDisabled(settings.data.value))
const sendable = computed(() => canSend(text.value, busy.value) && !disabled.value)

async function send() {
  if (!sendable.value) return
  try {
    await post.mutateAsync(text.value.trim())
    text.value = ''
  } catch (error) {
    notify.failure(error)
  }
}

function onKeydown(event: KeyboardEvent) {
  if (isSendShortcut(event)) {
    event.preventDefault()
    void send()
  }
}
</script>

<template>
  <form class="flex flex-col gap-2" @submit.prevent="send">
    <UiLabel :for="id" class="text-lg font-semibold">{{ t('messages.label') }}</UiLabel>
    <UiTextarea
      :id="id"
      v-model="text"
      rows="3"
      :maxlength="messageMaxLength"
      :disabled="disabled"
      :aria-describedby="`${id}-hint`"
      @keydown="onKeydown"
    />
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p :id="`${id}-hint`" class="text-sm text-muted-foreground">
        <template v-if="disabled">
          {{ t('messages.off') }}
          <NuxtLink :to="localePath('/settings')" class="underline underline-offset-4">
            {{ t('messages.offLink') }}
          </NuxtLink>
        </template>
        <template v-else>{{ t('messages.hint') }}</template>
      </p>
      <UiButton type="submit" :disabled="!sendable">
        <Send />
        {{ busy ? t('messages.sending') : t('messages.send') }}
      </UiButton>
    </div>
  </form>
</template>
