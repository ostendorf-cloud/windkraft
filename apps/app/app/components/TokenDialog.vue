<script setup lang="ts">
import { Copy } from '@lucide/vue'

// Shows the token of a runner exactly once. The token lives in the prop of this dialog only. The
// parent clears it when the dialog closes, and nothing else keeps it.
defineProps<{ token: string; title: string }>()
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
    <CustomDialogContent :close-label="t('dialog.close')" class="sm:max-w-xl">
      <UiDialogHeader>
        <UiDialogTitle>{{ title }}</UiDialogTitle>
        <UiDialogDescription>{{ t('token.once') }}</UiDialogDescription>
      </UiDialogHeader>
      <UiAlert variant="destructive" role="note">
        <UiAlertDescription>{{ t('token.warning') }}</UiAlertDescription>
      </UiAlert>
      <UiField>
        <UiFieldLabel for="runner-token">{{ t('token.label') }}</UiFieldLabel>
        <UiInput
          id="runner-token"
          :model-value="token"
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
    </CustomDialogContent>
  </UiDialog>
</template>
