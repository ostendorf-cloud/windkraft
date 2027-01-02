<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The button under a cursor list. While a page loads it does nothing, but it is not `disabled`: that would take
// the focus away from a person who loads page after page with the keyboard.
const props = defineProps<{ visible: boolean; loading: boolean }>()
const emit = defineEmits<{ more: [] }>()
const { t } = useI18n()

function more() {
  if (!props.loading) emit('more')
}
</script>

<template>
  <div v-if="visible" class="pt-4">
    <UiButton
      variant="outline"
      class="aria-disabled:cursor-default aria-disabled:opacity-50"
      :aria-disabled="loading"
      @click="more"
      >{{ t('states.loadMore') }}</UiButton
    >
  </div>
</template>
