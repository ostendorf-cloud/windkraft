<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The button under a cursor list.
defineProps<{ visible: boolean; loading: boolean }>()
const emit = defineEmits<{ more: [] }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="visible" class="pt-4">
    <UiButton variant="outline" :disabled="loading" @click="emit('more')">{{
      t('states.loadMore')
    }}</UiButton>
  </div>
</template>
