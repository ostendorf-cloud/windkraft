<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// "Away until": a date and time, and a button that ends the absence.
const props = defineProps<{ until: string | null; disabled: boolean }>()
const emit = defineEmits<{ save: [until: string | null] }>()
const { t } = useI18n()
const format = useFormat()

const value = ref('')
const error = ref<string | null>(null)

watch(
  () => props.until,
  (until) => {
    value.value = toLocalInput(until)
  },
  { immediate: true },
)

function store() {
  if (value.value === toLocalInput(props.until)) return
  const until = awayFromInput(value.value)
  error.value = until ? null : 'settings.notifications.away.invalid'
  if (until) emit('save', until)
}

function end() {
  error.value = null
  emit('save', null)
}
</script>

<template>
  <form class="flex flex-col gap-2" novalidate @submit.prevent="store">
    <UiField class="max-w-64" :data-invalid="!!error">
      <UiFieldLabel for="away-until">{{ t('settings.notifications.away.until') }}</UiFieldLabel>
      <UiInput
        id="away-until"
        v-model="value"
        type="datetime-local"
        :aria-invalid="!!error"
        @blur="store"
        @keydown.enter.prevent="store"
      />
    </UiField>
    <UiFieldError :errors="error ? [t(error)] : []" />
    <p v-if="until" class="text-sm text-muted-foreground" role="status">
      {{ t('settings.notifications.away.active', { time: format.dateTime(until) }) }}
    </p>
    <div class="flex flex-wrap gap-2">
      <UiButton v-if="until" type="button" variant="outline" :disabled="disabled" @click="end">
        {{ t('settings.notifications.away.end') }}
      </UiButton>
    </div>
  </form>
</template>
