<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The button under a cursor list. It keeps the focus while a page loads, for a person who loads page after
// page with the keyboard.
defineProps<{ visible: boolean; loading: boolean }>()
const emit = defineEmits<{ more: [] }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="visible" class="pt-4">
    <PendingButton variant="outline" :pending="loading" @click="emit('more')">{{
      t('states.loadMore')
    }}</PendingButton>
  </div>
</template>
