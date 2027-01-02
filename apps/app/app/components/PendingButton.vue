<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A button that starts or sends a request. While a request runs it does nothing, but it is not `disabled`:
// that would take the focus away from a person who uses the keyboard, also when the request fails.
// `disabled` is for every other reason, such as a missing value.
const props = defineProps<{ pending: boolean }>()
const emit = defineEmits<{ click: [event: MouseEvent] }>()

function press(event: MouseEvent) {
  // A submit button would submit its form, also for the Enter key in a field.
  if (props.pending) event.preventDefault()
  else emit('click', event)
}
</script>

<template>
  <UiButton
    class="aria-disabled:cursor-default aria-disabled:opacity-50"
    :aria-disabled="pending || undefined"
    @click="press"
  >
    <slot />
  </UiButton>
</template>
