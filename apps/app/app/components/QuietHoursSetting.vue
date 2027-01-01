<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The browser supplies the time zone when either time changes.
const props = defineProps<{ hours: Schemas['QuietHours'] | null; disabled: boolean; pending: boolean }>()
const emit = defineEmits<{ save: [hours: Schemas['QuietHours'] | null] }>()
const { t } = useI18n()
const zone = browserTimeZone()

const from = ref(defaultQuietHours.from)
const to = ref(defaultQuietHours.to)
const error = ref<string | null>(null)

// The times last stored, which stay known while the switch is off.
let saved = defaultQuietHours

const editing = ref(false)
// Every read of the settings hands over a new object. The fields follow only a change of the stored
// times, so another save keeps what the person has typed.
watch(
  [() => props.hours?.from, () => props.hours?.to],
  () => {
    if (!props.hours) return
    saved = { from: props.hours.from, to: props.hours.to }
    if (editing.value && (from.value !== saved.from || to.value !== saved.to)) return
    editing.value = false
    from.value = saved.from
    to.value = saved.to
  },
  { immediate: true },
)

function store() {
  error.value = null
  if (!props.pending && props.hours?.from === from.value && props.hours.to === to.value) {
    editing.value = false
    return
  }
  error.value = isQuietRange(from.value, to.value) ? null : 'settings.notifications.quiet.invalid'
  if (!error.value) emit('save', { from: from.value, to: to.value, time_zone: zone })
}

function toggle(on: boolean) {
  error.value = null
  if (!on) {
    editing.value = false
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
    <CustomSettingsRow
      ><template #control>
        <UiSwitch
          id="quiet-hours"
          :model-value="!!hours"
          :disabled="disabled"
          @update:model-value="toggle"
        /> </template
      ><UiFieldLabel for="quiet-hours">{{ t('settings.notifications.quiet.title') }}</UiFieldLabel>
    </CustomSettingsRow>
    <template v-if="hours">
      <div class="grid gap-3">
        <UiField class="sm:grid sm:grid-cols-2 sm:items-center" :data-invalid="!!error">
          <UiFieldLabel for="quiet-from">{{ t('settings.notifications.quiet.from') }}</UiFieldLabel>
          <UiInput
            id="quiet-from"
            v-model="from"
            type="time"
            class="max-w-36 sm:justify-self-end"
            :aria-invalid="!!error"
            @update:model-value="editing = true"
            @blur="store"
            @keydown.enter.prevent="store"
          />
        </UiField>
        <UiField class="sm:grid sm:grid-cols-2 sm:items-center" :data-invalid="!!error">
          <UiFieldLabel for="quiet-to">{{ t('settings.notifications.quiet.to') }}</UiFieldLabel>
          <UiInput
            id="quiet-to"
            v-model="to"
            type="time"
            class="max-w-36 sm:justify-self-end"
            :aria-invalid="!!error"
            @update:model-value="editing = true"
            @blur="store"
            @keydown.enter.prevent="store"
          />
        </UiField>
      </div>
      <UiFieldError :errors="error ? [t(error)] : []" />
      <p class="text-sm wrap-anywhere text-muted-foreground">
        {{ t('settings.notifications.quiet.zone', { zone: hours.time_zone }) }}
      </p>
      <p v-if="hours.time_zone !== zone" class="text-sm wrap-anywhere text-muted-foreground">
        {{ t('settings.notifications.quiet.zoneChanges', { zone }) }}
      </p>
    </template>
  </form>
</template>
