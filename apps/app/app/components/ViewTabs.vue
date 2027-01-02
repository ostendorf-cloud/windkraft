<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The views of one page, side by side. Each is a link that changes one query key, so a view can be shared and
// the filters stay. The first view needs no key.
const props = defineProps<{
  label: string
  /** The query key that holds the view. */
  param: string
  views: { value: string; label: string }[]
}>()

const route = useRoute()
const current = useQueryParam(props.param)
const active = computed(
  () => props.views.find((view) => view.value === current.value)?.value ?? props.views[0]?.value,
)
const links = computed(() =>
  props.views.map((view, index) => ({
    ...view,
    to: { query: { ...route.query, [props.param]: index === 0 ? undefined : view.value } },
  })),
)
</script>

<template>
  <nav :aria-label="label" class="inline-flex max-w-full self-start overflow-hidden rounded-lg border">
    <NuxtLink
      v-for="view in links"
      :key="view.value"
      :to="view.to"
      :aria-current="view.value === active ? 'page' : undefined"
      class="px-3.5 py-1.5 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:ring-inset aria-[current=page]:bg-accent aria-[current=page]:font-semibold aria-[current=page]:text-accent-foreground"
      >{{ view.label }}</NuxtLink
    >
  </nav>
</template>
