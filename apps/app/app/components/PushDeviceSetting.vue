<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// "Notify me on this device", as a switch in the card Notifications. The account menu has the same
// setting as a menu item: both follow the same state of the browser.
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
  <div class="flex flex-col gap-2">
    <UiField orientation="horizontal" class="w-auto">
      <UiSwitch id="push-device" :model-value="checked" :disabled="!usable" @update:model-value="toggle" />
      <UiFieldLabel for="push-device">{{ t('push.label') }}</UiFieldLabel>
    </UiField>
    <p class="text-sm text-muted-foreground" role="status">{{ hint }}</p>
  </div>
</template>
