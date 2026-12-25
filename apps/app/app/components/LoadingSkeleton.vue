<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The one loading state: bars in the shape of the content that comes, named for a screen reader. A place with a
// shape of its own gives its bars in the slot.
const props = withDefaults(
  defineProps<{
    shape?: SkeletonShape
    /** How many rows, cards, columns or fields. */
    count?: number
    /** The columns of `cards`, for a place with another grid. */
    grid?: string
  }>(),
  { shape: 'rows', count: undefined, grid: 'lg:grid-cols-2' },
)

const { t } = useI18n()
const counts = { rows: 5, cards: 4, charts: 3, chart: 1, board: 4, form: 2, detail: 1, tiles: 4 }
const bars = computed(() => props.count ?? counts[props.shape])
</script>

<template>
  <div
    role="status"
    :data-shape="shape"
    class="min-w-0"
    :class="{
      'flex flex-col gap-2': shape === 'rows',
      [`grid gap-4 ${grid}`]: shape === 'cards',
      'flex flex-col gap-4': shape === 'charts' || shape === 'form',
      'flex gap-4 overflow-hidden': shape === 'board',
      'flex flex-col gap-3': shape === 'detail',
    }"
  >
    <span class="sr-only">{{ t('states.loading') }}</span>
    <slot>
      <template v-if="shape === 'rows'">
        <UiSkeleton v-for="n in bars" :key="n" class="h-16" />
      </template>
      <template v-else-if="shape === 'cards'">
        <UiSkeleton v-for="n in bars" :key="n" class="h-40" />
      </template>
      <template v-else-if="shape === 'charts'">
        <div v-for="n in bars" :key="n" class="flex flex-col gap-3 rounded-xl border p-4">
          <UiSkeleton class="h-4 w-40 max-w-full" />
          <UiSkeleton class="h-46" />
        </div>
      </template>
      <UiSkeleton v-else-if="shape === 'chart'" class="h-46" />
      <template v-else-if="shape === 'board'">
        <div v-for="n in bars" :key="n" class="flex w-80 shrink-0 flex-col gap-3">
          <UiSkeleton class="h-4 w-32" />
          <UiSkeleton v-for="block in 3" :key="block" class="h-24" />
        </div>
      </template>
      <template v-else-if="shape === 'form'">
        <div v-for="n in bars" :key="n" class="flex flex-col gap-2">
          <UiSkeleton class="h-4 w-32 max-w-full" />
          <UiSkeleton class="h-10" />
        </div>
      </template>
      <template v-else-if="shape === 'detail'">
        <UiSkeleton class="h-8 w-2/3" />
        <UiSkeleton class="h-24" />
        <UiSkeleton class="h-40" />
      </template>
    </slot>
  </div>
</template>
