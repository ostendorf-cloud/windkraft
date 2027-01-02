<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

// A dialog with a form: title, text, the message of a failed request, the fields and the buttons.
// The parent owns the values and sends the request. Input stays when the request fails.
const props = withDefaults(
  defineProps<{
    title: string
    description?: string
    submitLabel: string
    /** The request runs. */
    busy?: boolean
    /** The form cannot be sent yet for another reason. */
    disabled?: boolean
    failure?: string | null
    wide?: boolean
  }>(),
  { description: undefined, busy: false, disabled: false, failure: null, wide: false },
)
const emit = defineEmits<{ submit: [] }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const formId = useId()

// A failure moves the focus to the first field that is wrong.
watch(
  () => props.failure,
  async () => {
    await nextTick()
    document.querySelector<HTMLElement>(`[id="${formId}"] [aria-invalid="true"]`)?.focus()
  },
)

// The Enter key in a field submits too.
function submit() {
  if (!props.busy && !props.disabled) emit('submit')
}

/** The parent calls it after it set errors on fields. */
function focusInvalid() {
  void nextTick(() => document.querySelector<HTMLElement>(`[id="${formId}"] [aria-invalid="true"]`)?.focus())
}
defineExpose({ focusInvalid })
</script>

<template>
  <UiDialog v-model:open="open">
    <CustomDialogContent
      :close-label="t('dialog.close')"
      class="max-h-dvh overflow-y-auto"
      :class="wide ? 'sm:max-w-3xl' : 'sm:max-w-xl'"
    >
      <UiDialogHeader>
        <UiDialogTitle>{{ title }}</UiDialogTitle>
        <UiDialogDescription>{{ description ?? title }}</UiDialogDescription>
      </UiDialogHeader>
      <form :id="formId" novalidate class="flex min-w-0 flex-col gap-4" @submit.prevent="submit">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="wrap-anywhere">{{ failure }}</UiAlertDescription>
        </UiAlert>
        <slot />
      </form>
      <CustomDialogFooter :close-label="t('dialog.cancel')">
        <PendingButton type="submit" :form="formId" :pending="busy" :disabled="disabled">{{
          submitLabel
        }}</PendingButton>
      </CustomDialogFooter>
    </CustomDialogContent>
  </UiDialog>
</template>
