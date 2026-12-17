<script setup lang="ts">
// Local stand-in for a control of the shared UI library. It is replaced by the
// library button, with the same props, in the step that wires the library in.
withDefaults(
  defineProps<{
    variant?: 'default' | 'primary' | 'ghost' | 'destructive'
    size?: 'default' | 'icon'
    type?: 'button' | 'submit'
    disabled?: boolean
  }>(),
  { variant: 'default', size: 'default', type: 'button', disabled: false },
)
</script>

<template>
  <button class="base-button" :type="type" :disabled="disabled" :data-variant="variant" :data-size="size">
    <slot />
  </button>
</template>
