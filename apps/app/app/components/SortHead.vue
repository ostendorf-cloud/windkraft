<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The header of a column that sorts its table by click and by keyboard. The arrow and `aria-sort` name the
// order of the column that sorts.
const props = defineProps<{
  label: string
  column: LineSort['column']
  sort: LineSort
}>()
defineEmits<{ sort: [column: LineSort['column']] }>()

const order = computed(() => {
  if (props.sort.column !== props.column) return 'none'
  return props.sort.descending ? 'descending' : 'ascending'
})
const arrow = computed(() => ({ none: '↕', descending: '↓', ascending: '↑' })[order.value])
</script>

<template>
  <UiTableHead class="text-right" :aria-sort="order">
    <button
      type="button"
      class="inline-flex min-h-6 cursor-pointer items-center gap-1 rounded-sm font-medium focus-visible:outline-2 focus-visible:outline-ring"
      @click="$emit('sort', column)"
    >
      {{ label }}<span aria-hidden="true" class="text-muted-foreground">{{ arrow }}</span>
    </button>
  </UiTableHead>
</template>
