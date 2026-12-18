<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A labelled select for the filters of a list. The value lives in the URL, the parent binds it.
defineProps<{
  label: string
  options: { value: string; label: string }[]
}>()

const model = defineModel<string>({ required: true })
const id = useId()
</script>

<template>
  <div class="flex flex-col gap-1.5">
    <UiLabel :for="id" class="text-muted-foreground">{{ label }}</UiLabel>
    <UiNativeSelect :id="id" v-model="model">
      <UiNativeSelectOption v-for="option in options" :key="option.value" :value="option.value">
        {{ option.label }}
      </UiNativeSelectOption>
    </UiNativeSelect>
  </div>
</template>
