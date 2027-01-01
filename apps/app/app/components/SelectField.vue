<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A labeled select with a hint and the error of its field. The error is a message key.
const props = withDefaults(
  defineProps<{
    label: string
    options: { value: string; label: string }[]
    error?: string
    hint?: string
    required?: boolean
    setting?: boolean
  }>(),
  { setting: false, error: undefined, hint: undefined, required: false },
)

const model = defineModel<string>({ required: true })
const { t } = useI18n()
const id = useId()
const describedBy = computed(
  () =>
    [props.hint ? `${id}-hint` : '', props.error ? `${id}-error` : ''].filter(Boolean).join(' ') || undefined,
)
</script>

<template>
  <UiField :data-invalid="!!error" :class="setting ? 'sm:grid sm:grid-cols-2 sm:items-center' : undefined">
    <UiFieldLabel :for="id">{{ label }}</UiFieldLabel>
    <UiNativeSelect
      :id="id"
      v-model="model"
      class="w-full"
      :class="setting ? 'sm:col-start-2 sm:row-start-1 sm:row-span-2' : undefined"
      :aria-required="required ? 'true' : undefined"
      :aria-invalid="!!error"
      :aria-describedby="describedBy"
    >
      <UiNativeSelectOption v-for="option in options" :key="option.value" :value="option.value">
        {{ option.label }}
      </UiNativeSelectOption>
    </UiNativeSelect>
    <UiFieldDescription v-if="hint" :id="`${id}-hint`">{{ hint }}</UiFieldDescription>
    <UiFieldError :id="`${id}-error`" :errors="error ? [t(error)] : []" />
  </UiField>
</template>
