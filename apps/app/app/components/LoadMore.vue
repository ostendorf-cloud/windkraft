<script setup lang="ts">
// The button under a cursor list.
defineProps<{ visible: boolean; loading: boolean }>()
const emit = defineEmits<{ more: [] }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="visible" class="pt-4">
    <BaseButton :disabled="loading" @click="emit('more')">{{ t('states.loadMore') }}</BaseButton>
  </div>
</template>
