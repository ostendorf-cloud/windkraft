<script setup lang="ts">
// Local stand-in for the select of the shared UI library. It is replaced by the
// library select, with the same props, in the step that wires the library in.
export interface SelectOption {
  value: string
  label: string
}

defineProps<{
  label: string
  options: SelectOption[]
  /** Hide the label visually. It stays for screen readers. */
  hideLabel?: boolean
}>()

const model = defineModel<string>({ required: true })
const id = useId()
</script>

<template>
  <div class="inline-flex flex-col gap-1">
    <label :for="id" :class="hideLabel ? 'sr-only' : 'text-sm text-muted-foreground'">{{ label }}</label>
    <select :id="id" v-model="model" class="base-select">
      <option v-for="option in options" :key="option.value" :value="option.value">
        {{ option.label }}
      </option>
    </select>
  </div>
</template>
