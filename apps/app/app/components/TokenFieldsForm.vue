<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const props = defineProps<{ fields: TokenFields; stepKey?: string }>()
const { t } = useI18n()
const settings = useSettingsQuery()
const format = useFormat()
const inherited = computed(() => inheritedTokenFields(props.stepKey ?? '', settings.data.value))
function hint(value: number) {
  return t('limits.defaultValue', { value: value === 0 ? t('limits.off') : format.number(value) })
}
// One event holds both, so that a parent never stores the values without knowing that a field is unreadable.
const emit = defineEmits<{ edit: [fields: TokenFields, invalid: boolean] }>()
const invalid = reactive(new Set<keyof TokenFields>())

// An unreadable number keeps the last value that could be read. Only an empty field inherits again.
function input(key: keyof TokenFields, field: HTMLInputElement) {
  const fields = { ...props.fields }
  if (field.validity.badInput) invalid.add(key)
  else {
    invalid.delete(key)
    fields[key] = field.value === '' ? null : Number(field.value)
  }
  emit('edit', fields, invalid.size > 0)
}
</script>
<template>
  <div class="flex flex-col gap-3 wrap-anywhere">
    <p class="text-sm text-muted-foreground">{{ t('limits.weight') }} {{ t('limits.inherit') }}</p>
    <div class="flex flex-wrap gap-3">
      <div class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :max="128000"
          :label="t('limits.command')"
          :hint="stepKey === undefined ? t('limits.commandHint') : hint(inherited.command_output_chars)"
          :model-value="String(fields.command_output_chars ?? '')"
          :error="invalid.has('command_output_chars') ? 'errors.field.invalid_format' : undefined"
          @number-input="input('command_output_chars', $event)"
        />
      </div>
      <div class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :label="t('limits.warn')"
          :hint="stepKey === undefined ? undefined : hint(inherited.run_warning_tokens)"
          :model-value="String(fields.run_warning_tokens ?? '')"
          :error="invalid.has('run_warning_tokens') ? 'errors.field.invalid_format' : undefined"
          @number-input="input('run_warning_tokens', $event)"
        />
      </div>
      <div class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :label="t('limits.stop')"
          :hint="stepKey === undefined ? undefined : hint(inherited.run_stop_tokens)"
          :model-value="String(fields.run_stop_tokens ?? '')"
          :error="invalid.has('run_stop_tokens') ? 'errors.field.invalid_format' : undefined"
          @number-input="input('run_stop_tokens', $event)"
        />
      </div>
      <div v-if="stepKey !== undefined" class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :label="t('limits.tokens')"
          :hint="stepKey === undefined ? undefined : hint(inherited.task_limit_tokens)"
          :model-value="String(fields.task_limit_tokens ?? '')"
          :error="invalid.has('task_limit_tokens') ? 'errors.field.invalid_format' : undefined"
          @number-input="input('task_limit_tokens', $event)"
        />
      </div>
    </div>
    <p class="text-sm text-muted-foreground">{{ t('limits.codex') }}</p>
  </div>
</template>
