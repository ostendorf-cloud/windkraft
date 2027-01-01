<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { LocationQueryRaw } from 'vue-router'

// A view with an optional detail in a panel at the side. The view stays where it is below the panel, so its
// scroll position and its filters are there when the panel closes. On a phone the panel fills the screen.
// What is open lives in the URL: closing takes it out.
const props = withDefaults(
  defineProps<{
    detail: boolean
    closeLabel: string
    /** More query keys that only the panel uses: they go when it closes. */
    panelKeys?: readonly string[]
  }>(),
  { panelKeys: () => [] },
)

const route = useRoute()
const router = useRouter()

/** The query keys that open a panel. */
const keys = ['task', 'proposal', 'details'] as const
const first = (value: unknown) => (Array.isArray(value) ? value[0] : value)
/** The item that is open, for the focus afterwards. It stays known after the panel closed. */
const last = ref<string | null>(null)
watch(
  () => keys.map((key) => first(route.query[key])).find((value) => typeof value === 'string' && value),
  (value) => {
    if (typeof value === 'string') last.value = value
  },
  { immediate: true },
)

const list = useTemplateRef<HTMLElement>('list')

function close() {
  const query: LocationQueryRaw = { ...route.query }
  for (const key of [...keys, ...props.panelKeys]) query[key] = undefined
  const target = { path: route.path, query, hash: route.hash }
  // Opened from this view: back, so the browser does not hold the same view twice.
  if (router.options.history.state.back === router.resolve(target).fullPath) router.back()
  else void router.replace(target)
}

/** The panel takes the focus itself. The heading of the detail takes it once the detail is there. */
function opened(event: Event) {
  event.preventDefault()
  ;(event.target as HTMLElement | null)?.focus()
}

/** The focus goes back to the row of the item. A row that left the list leaves it to the title. */
function closed(event: Event) {
  event.preventDefault()
  const row = last.value
    ? list.value?.querySelector<HTMLElement>(`[data-item="${CSS.escape(last.value)}"]`)
    : null
  const target = row?.matches('a, button') ? row : row?.querySelector<HTMLElement>('a, button')
  ;(target ?? list.value?.querySelector<HTMLElement>('h1'))?.focus({ preventScroll: !!target })
}

/** A message of the app is not outside: closing it must not close the panel. */
function outside(event: Event) {
  const target = (event as CustomEvent<{ originalEvent: Event }>).detail.originalEvent.target
  if (target instanceof Element && target.closest('[data-sonner-toaster]')) event.preventDefault()
}

const open = computed({
  get: () => props.detail,
  set: (value: boolean) => {
    if (!value) close()
  },
})
</script>

<template>
  <div ref="list" class="min-w-0"><slot /></div>
  <UiSheet v-model:open="open">
    <CustomSheetContent
      :close-label="closeLabel"
      :aria-describedby="undefined"
      data-testid="side-panel"
      class="w-full gap-0 overflow-y-auto outline-none bg-card p-4 text-card-foreground motion-reduce:animate-none! motion-reduce:transition-none sm:max-w-none md:w-[35rem] md:max-w-[35rem] md:p-6"
      @open-auto-focus="opened"
      @close-auto-focus="closed"
      @interact-outside="outside"
    >
      <slot name="detail" />
    </CustomSheetContent>
  </UiSheet>
</template>
