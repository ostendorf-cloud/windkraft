<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A dialog that asks before something that cannot be taken back, and names what is lost.
// It closes itself when the person chooses. The parent sends the request.
const props = withDefaults(
  defineProps<{
    title: string
    description: string
    confirmLabel: string
    cancelLabel: string
    destructive?: boolean
    /** A request of the parent runs. */
    busy?: boolean
    /** Nothing can be confirmed yet for another reason. */
    disabled?: boolean
  }>(),
  { destructive: true, busy: false, disabled: false },
)
const emit = defineEmits<{ confirm: [] }>()
const open = defineModel<boolean>('open', { required: true })

// The dialog stays on the page while it fades out, where a second press would confirm again.
let confirmed = false
watch(open, (isOpen) => {
  if (isOpen) confirmed = false
})

// The parent hears the choice before the dialog closes, so that it still knows what the choice is about.
function confirm() {
  if (props.busy || confirmed) return
  confirmed = true
  emit('confirm')
  open.value = false
}
</script>

<template>
  <UiAlertDialog v-model:open="open">
    <UiAlertDialogContent>
      <UiAlertDialogHeader>
        <UiAlertDialogTitle class="wrap-anywhere">{{ title }}</UiAlertDialogTitle>
        <UiAlertDialogDescription class="wrap-anywhere">{{ description }}</UiAlertDialogDescription>
      </UiAlertDialogHeader>
      <UiAlertDialogFooter>
        <UiAlertDialogCancel>{{ cancelLabel }}</UiAlertDialogCancel>
        <PendingButton
          :variant="destructive ? 'destructive' : 'default'"
          :pending="busy"
          :disabled="disabled"
          @click="confirm"
        >
          {{ confirmLabel }}
        </PendingButton>
      </UiAlertDialogFooter>
    </UiAlertDialogContent>
  </UiAlertDialog>
</template>
