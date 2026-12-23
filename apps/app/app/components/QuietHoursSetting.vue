<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Quiet hours: a switch, two times and the time zone. The switch saves at once with the times shown, a
// change of the times when the person saves it. The time zone is the one of the browser that saves.
const props = defineProps<{ hours: Schemas['QuietHours'] | null; disabled: boolean }>()
const emit = defineEmits<{ save: [hours: Schemas['QuietHours'] | null] }>()
const { t } = useI18n()
const zone = browserTimeZone()

const from = ref(defaultQuietHours.from)
const to = ref(defaultQuietHours.to)
const error = ref<string | null>(null)

// The times last stored, which stay known while the switch is off.
let saved = defaultQuietHours

// Every read of the settings hands over a new object. The fields follow only a change of the stored
// times, so another save keeps what the person has typed.
watch(
  [() => props.hours?.from, () => props.hours?.to],
  () => {
    if (!props.hours) return
    saved = { from: props.hours.from, to: props.hours.to }
    from.value = saved.from
    to.value = saved.to
  },
  { immediate: true },
)

function store() {
  error.value = isQuietRange(from.value, to.value) ? null : 'settings.notifications.quiet.invalid'
  if (!error.value) emit('save', { from: from.value, to: to.value, time_zone: zone })
}

function toggle(on: boolean) {
  error.value = null
  if (!on) {
    emit('save', null)
    return
  }
  // The fields are hidden while the switch is off, so times that cannot be saved are replaced.
  if (!isQuietRange(from.value, to.value)) {
    from.value = saved.from
    to.value = saved.to
  }
  store()
}
</script>

<template>
  <form class="flex flex-col gap-3" novalidate @submit.prevent="store">
    <UiField orientation="horizontal" class="w-auto">
      <UiSwitch id="quiet-hours" :model-value="!!hours" :disabled="disabled" @update:model-value="toggle" />
      <UiFieldLabel for="quiet-hours">{{ t('settings.notifications.quiet.title') }}</UiFieldLabel>
    </UiField>
    <template v-if="hours">
      <div class="flex flex-wrap gap-3">
        <UiField class="w-36" :data-invalid="!!error">
          <UiFieldLabel for="quiet-from">{{ t('settings.notifications.quiet.from') }}</UiFieldLabel>
          <UiInput id="quiet-from" v-model="from" type="time" :aria-invalid="!!error" />
        </UiField>
        <UiField class="w-36" :data-invalid="!!error">
          <UiFieldLabel for="quiet-to">{{ t('settings.notifications.quiet.to') }}</UiFieldLabel>
          <UiInput id="quiet-to" v-model="to" type="time" :aria-invalid="!!error" />
        </UiField>
      </div>
      <UiFieldError :errors="error ? [t(error)] : []" />
      <p class="text-sm wrap-anywhere text-muted-foreground">
        {{ t('settings.notifications.quiet.zone', { zone: hours.time_zone }) }}
      </p>
      <p v-if="hours.time_zone !== zone" class="text-sm wrap-anywhere text-muted-foreground">
        {{ t('settings.notifications.quiet.zoneChanges', { zone }) }}
      </p>
      <div>
        <UiButton type="submit" variant="outline" :disabled="disabled">
          {{ t('settings.notifications.quiet.save') }}
        </UiButton>
      </div>
    </template>
  </form>
</template>
