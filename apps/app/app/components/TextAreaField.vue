<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A labeled text area with a hint, an optional character count and the error of its field.
const props = withDefaults(
  defineProps<{
    label: string
    error?: string
    hint?: string
    maxlength?: number
    rows?: number
    mono?: boolean
    required?: boolean
    /** The autocomplete attribute. Off by default: a login must not end up in the autofill of the browser. */
    autocomplete?: string
    /** Show "n of max" under the field. */
    count?: boolean
  }>(),
  {
    error: undefined,
    hint: undefined,
    maxlength: undefined,
    rows: 4,
    mono: false,
    required: false,
    autocomplete: 'off',
    count: false,
  },
)

const model = defineModel<string>({ required: true })
const { t } = useI18n()
const id = useId()
const describedBy = computed(
  () =>
    [props.hint ? `${id}-hint` : '', props.count ? `${id}-count` : '', props.error ? `${id}-error` : '']
      .filter(Boolean)
      .join(' ') || undefined,
)
</script>

<template>
  <UiField :data-invalid="!!error">
    <UiFieldLabel :for="id">{{ label }}</UiFieldLabel>
    <UiTextarea
      :id="id"
      v-model="model"
      :rows="rows"
      :autocomplete="autocomplete"
      :maxlength="maxlength"
      :class="mono ? 'font-mono text-sm' : undefined"
      :aria-required="required ? 'true' : undefined"
      :aria-invalid="!!error"
      :aria-describedby="describedBy"
    />
    <UiFieldDescription v-if="hint" :id="`${id}-hint`">{{ hint }}</UiFieldDescription>
    <p v-if="count && maxlength" :id="`${id}-count`" class="text-sm text-muted-foreground tabular-nums">
      {{ t('field.count', { count: model.length, max: maxlength }) }}
    </p>
    <UiFieldError :id="`${id}-error`" :errors="error ? [t(error)] : []" />
  </UiField>
</template>
