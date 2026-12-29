<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
defineProps<{ step?: boolean }>()
const model = defineModel<TokenFields>({ required: true })
const { t } = useI18n()
function set(key: keyof TokenFields, text: string) {
  model.value = { ...model.value, [key]: text.trim() === '' ? null : Number(text) }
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
          :hint="t('limits.commandHint')"
          :model-value="String(model.command_output_chars ?? '')"
          @update:model-value="set('command_output_chars', $event)"
        />
      </div>
      <div class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :label="t('limits.warn')"
          :model-value="String(model.run_warning_tokens ?? '')"
          @update:model-value="set('run_warning_tokens', $event)"
        />
      </div>
      <div class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :label="t('limits.stop')"
          :model-value="String(model.run_stop_tokens ?? '')"
          @update:model-value="set('run_stop_tokens', $event)"
        />
      </div>
      <div v-if="step" class="w-48 max-w-full">
        <TextField
          type="number"
          :min="0"
          :label="t('limits.tokens')"
          :model-value="String(model.task_limit_tokens ?? '')"
          @update:model-value="set('task_limit_tokens', $event)"
        />
      </div>
    </div>
    <p class="text-sm text-muted-foreground">{{ t('limits.codex') }}</p>
  </div>
</template>
