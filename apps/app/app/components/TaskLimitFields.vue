<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The three limits of a task: estimated cost, runs and run time. An empty field is "no value": in the
// settings no limit, at a task the default of the settings. The hints say which.
defineProps<{
  errors: Partial<Record<LimitField, string>>
  hints?: Partial<Record<LimitField, string>>
}>()

const model = defineModel<LimitDrafts>({ required: true })
const { t } = useI18n()

function set(field: LimitField, value: string) {
  model.value = { ...model.value, [field]: value }
}
</script>

<template>
  <div class="flex flex-wrap items-start gap-3">
    <div class="w-48 max-w-full">
      <TextField
        :model-value="model.tokens ?? ''"
        :label="t('limits.tokens')"
        :hint="t('limits.taskHint')"
        :error="errors.tokens"
        @update:model-value="set('tokens', $event)"
      />
    </div>
    <div class="w-40">
      <TextField
        :model-value="model.cost"
        :label="t('limits.cost')"
        :hint="hints?.cost"
        :error="errors.cost"
        @update:model-value="set('cost', $event)"
      />
    </div>
    <div class="w-40">
      <TextField
        :model-value="model.runs"
        :label="t('limits.runs')"
        :hint="hints?.runs"
        :error="errors.runs"
        @update:model-value="set('runs', $event)"
      />
    </div>
    <div class="w-40">
      <TextField
        :model-value="model.minutes"
        :label="t('limits.minutes')"
        :hint="hints?.minutes"
        :error="errors.minutes"
        @update:model-value="set('minutes', $event)"
      />
    </div>
  </div>
</template>
