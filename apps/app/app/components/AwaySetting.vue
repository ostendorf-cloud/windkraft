<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// "Away until": a date and time, and a button that ends the absence.
const props = defineProps<{ until: string | null; disabled: boolean; pending: boolean }>()
const emit = defineEmits<{ save: [until: string | null] }>()
const { t } = useI18n()
const format = useFormat()

const value = ref('')
const error = ref<string | null>(null)

const editing = ref(false)
watch(
  () => props.until,
  (until) => {
    const stored = toLocalInput(until)
    if (editing.value && value.value !== stored) return
    editing.value = false
    value.value = stored
  },
  { immediate: true },
)

function store() {
  error.value = null
  if (!props.pending && value.value === toLocalInput(props.until)) {
    editing.value = false
    return
  }
  const until = awayFromInput(value.value)
  error.value = until ? null : 'settings.notifications.away.invalid'
  if (until) emit('save', until)
}

function end() {
  editing.value = false
  error.value = null
  emit('save', null)
}
</script>

<template>
  <form class="flex flex-col gap-2" novalidate @submit.prevent="store">
    <UiField class="sm:grid sm:grid-cols-2 sm:items-center" :data-invalid="!!error">
      <UiFieldLabel for="away-until">{{ t('settings.notifications.away.until') }}</UiFieldLabel>
      <UiInput
        id="away-until"
        v-model="value"
        class="max-w-64 sm:justify-self-end"
        type="datetime-local"
        :aria-invalid="!!error"
        @update:model-value="editing = true"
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
