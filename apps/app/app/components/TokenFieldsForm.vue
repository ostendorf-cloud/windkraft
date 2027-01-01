<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const props = defineProps<{ stepKey?: string }>()
const model = defineModel<TokenFields>({ required: true })
const { t } = useI18n()
const settings = useSettingsQuery()
const format = useFormat()
const inherited = computed(() => inheritedTokenFields(props.stepKey ?? '', settings.data.value))
function hint(value: number) {
  return t('limits.defaultValue', { value: value === 0 ? t('limits.off') : format.number(value) })
}
const emit = defineEmits<{ invalid: [value: boolean]; edit: [] }>()
const invalid = reactive(new Set<keyof TokenFields>())
let pending: { key: keyof TokenFields; text: string } | undefined

function input(key: keyof TokenFields, field: HTMLInputElement) {
  emit('edit')
  if (field.validity.badInput) {
    invalid.add(key)
    pending = undefined
  } else {
    invalid.delete(key)
    pending = { key, text: field.value }
  }
  emit('invalid', invalid.size > 0)
}

// Commit before the surrounding form handles change or Enter. Blur can occur without change.
function commit() {
  if (!pending) return
  const { key, text } = pending
  pending = undefined
  model.value = { ...model.value, [key]: text === '' ? null : Number(text) }
}
</script>
<template>
  <div class="flex flex-col gap-3 wrap-anywhere" @change="commit" @keydown.enter="commit" @focusout="commit">
    <p class="text-sm text-muted-foreground">{{ t('limits.weight') }} {{ t('limits.inherit') }}</p>
    <div class="flex flex-wrap gap-3">
      <div class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :max="128000"
          :label="t('limits.command')"
          :hint="stepKey === undefined ? t('limits.commandHint') : hint(inherited.command_output_chars)"
          :model-value="String(model.command_output_chars ?? '')"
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
          :model-value="String(model.run_warning_tokens ?? '')"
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
          :model-value="String(model.run_stop_tokens ?? '')"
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
          :model-value="String(model.task_limit_tokens ?? '')"
          :error="invalid.has('task_limit_tokens') ? 'errors.field.invalid_format' : undefined"
          @number-input="input('task_limit_tokens', $event)"
        />
      </div>
    </div>
    <p class="text-sm text-muted-foreground">{{ t('limits.codex') }}</p>
  </div>
</template>
