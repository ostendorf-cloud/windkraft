<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Copy } from '@lucide/vue'

// Shows a token, of a runner or of a person, exactly once. The token lives in the prop of this dialog only. The
// parent clears it when the dialog closes, and nothing else keeps it.
// `command` is what takes the token, shown below it.
defineProps<{ token: string; title: string; hint?: string; command?: string }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const notify = useNotify()

async function copy(token: string) {
  try {
    await navigator.clipboard.writeText(token)
    notify.success(t('token.copied'))
  } catch {
    notify.error(t('token.copyFailed'))
  }
}
</script>

<template>
  <UiDialog v-model:open="open">
    <!-- The token is shown once. Only the button closes the dialog: Escape and a click outside do not. -->
    <UiDialogContent
      class="sm:max-w-xl"
      :show-close-button="false"
      @escape-key-down.prevent
      @interact-outside.prevent
      @pointer-down-outside.prevent
    >
      <UiDialogHeader>
        <UiDialogTitle>{{ title }}</UiDialogTitle>
        <UiDialogDescription>{{ hint ?? t('token.once') }}</UiDialogDescription>
      </UiDialogHeader>
      <UiAlert variant="destructive" role="note">
        <UiAlertDescription>{{ t('token.warning') }}</UiAlertDescription>
      </UiAlert>
      <UiField>
        <UiFieldLabel for="token-value">{{ t('token.label') }}</UiFieldLabel>
        <UiInput
          id="token-value"
          :model-value="token"
          readonly
          class="font-mono"
          @focus="($event.target as HTMLInputElement).select()"
        />
      </UiField>
      <UiField v-if="command">
        <UiFieldLabel for="token-command">{{ t('token.command') }}</UiFieldLabel>
        <UiInput
          id="token-command"
          :model-value="command"
          readonly
          class="font-mono"
          @focus="($event.target as HTMLInputElement).select()"
        />
      </UiField>
      <CustomDialogFooter :close-label="t('token.done')">
        <UiButton type="button" @click="copy(token)">
          <Copy />
          {{ t('token.copy') }}
        </UiButton>
      </CustomDialogFooter>
    </UiDialogContent>
  </UiDialog>
</template>
