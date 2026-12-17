<script setup lang="ts">
// Local stand-in for the popover or dropdown menu of the shared UI library. It
// is replaced by the library component in the step that wires the library in.
withDefaults(
  defineProps<{
    label: string
    direction?: 'up' | 'down'
    /** The edge of the trigger the panel lines up with. Use `end` at the right edge of the page. */
    align?: 'start' | 'end'
  }>(),
  { direction: 'up', align: 'start' },
)

const open = ref(false)
const root = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const panelId = useId()

function close(returnFocus: boolean) {
  open.value = false
  if (returnFocus) trigger.value?.focus()
}

function onDocumentPointer(event: PointerEvent) {
  if (open.value && root.value && !root.value.contains(event.target as Node)) close(false)
}

// Escape closes the menu and goes no further, so a surrounding dialog or navigation stays open.
function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && open.value) {
    event.stopPropagation()
    close(true)
  }
}

// Focus that leaves the menu closes it.
function onFocusout(event: FocusEvent) {
  const next = event.relatedTarget as Node | null
  if (open.value && next && root.value && !root.value.contains(next)) close(false)
}

onMounted(() => {
  document.addEventListener('pointerdown', onDocumentPointer)
})
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocumentPointer)
})
</script>

<template>
  <div ref="root" class="relative" @focusout="onFocusout" @keydown="onKeydown">
    <button
      ref="trigger"
      type="button"
      class="base-button w-full justify-start"
      data-variant="ghost"
      :aria-expanded="open"
      :aria-controls="panelId"
      @click="open = !open"
    >
      <slot name="trigger" />
      <span class="sr-only">{{ label }}</span>
    </button>
    <div
      v-show="open"
      :id="panelId"
      class="base-menu max-w-[calc(100vw-2rem)]"
      :class="[
        direction === 'down' ? 'top-full mt-1' : 'bottom-full mb-1',
        align === 'end' ? 'right-0' : 'left-0',
      ]"
      role="group"
      :aria-label="label"
    >
      <slot :close="() => close(true)" />
    </div>
  </div>
</template>
