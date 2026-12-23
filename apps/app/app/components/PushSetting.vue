<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// "Notify me on this device", in the menu of the person. It explains why it cannot work when it cannot.
const { t } = useI18n()
const push = usePush()

onMounted(() => push.refresh())

const checked = computed(() => push.state.value === 'on')
const usable = computed(() => ['on', 'off'].includes(push.state.value) && !push.busy.value)

function toggle(value: boolean | 'indeterminate') {
  if (value === true) void push.enable()
  else void push.disable()
}

const hint = computed(() => {
  if (push.failed.value) return t('push.hint.failed')
  switch (push.state.value) {
    case 'unsupported':
      return t('push.hint.unsupported')
    case 'install':
      return t('push.hint.install')
    case 'unconfigured':
      return t('push.hint.unconfigured')
    case 'denied':
      return t('push.hint.denied')
    default:
      return t('push.hint.device')
  }
})
</script>

<template>
  <UiDropdownMenuCheckboxItem
    :model-value="checked"
    :disabled="!usable"
    @select.prevent
    @update:model-value="toggle"
  >
    {{ t('push.label') }}
  </UiDropdownMenuCheckboxItem>
  <p class="px-2 pb-1.5 text-xs text-muted-foreground" role="status">{{ hint }}</p>
</template>
