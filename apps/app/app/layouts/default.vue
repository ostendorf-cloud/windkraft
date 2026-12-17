<script setup lang="ts">
const { t } = useI18n()
const route = useRoute()
const navOpen = ref(false)
const header = ref<HTMLElement | null>(null)
const sidebar = ref<HTMLElement | null>(null)

useLiveUpdates()
useFocusMainHeading()

function closeNav(returnFocus: boolean) {
  navOpen.value = false
  if (returnFocus) header.value?.querySelector('button')?.focus()
}

watch(
  () => route.fullPath,
  () => closeNav(false),
)

// While the phone navigation is open the page behind is inert, Escape closes it
// and Tab stays between the toggle and the navigation.
function onKeydown(event: KeyboardEvent) {
  if (!navOpen.value) return
  if (event.key === 'Escape') {
    event.preventDefault()
    closeNav(true)
    return
  }
  if (event.key !== 'Tab') return
  const focusable = [header.value, sidebar.value].flatMap((root) =>
    root ? [...root.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), select')] : [],
  )
  const first = focusable[0]
  const last = focusable.at(-1)
  if (!first || !last) return
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault()
    first.focus()
  }
}

watch(navOpen, async (open) => {
  if (!open) return
  await nextTick()
  sidebar.value?.querySelector<HTMLElement>('a[href]')?.focus()
})

// The navigation is a fixed sidebar from the medium width on.
let wide: MediaQueryList | null = null
function onWideChange() {
  if (wide?.matches) navOpen.value = false
}
onMounted(() => {
  wide = window.matchMedia('(min-width: 768px)')
  wide.addEventListener('change', onWideChange)
})
onBeforeUnmount(() => wide?.removeEventListener('change', onWideChange))
</script>

<template>
  <div class="min-h-dvh md:grid md:grid-cols-[var(--sidebar-width)_1fr]" @keydown="onKeydown">
    <SkipLink :inert="navOpen" />
    <header ref="header" class="flex items-center gap-2 border-b p-2 md:hidden">
      <BaseButton
        variant="ghost"
        size="icon"
        :aria-expanded="navOpen"
        aria-controls="app-sidebar"
        @click="navOpen = !navOpen"
      >
        <Icon :name="navOpen ? 'lucide:x' : 'lucide:menu'" aria-hidden="true" />
        <span class="sr-only">{{ t('nav.toggle') }}</span>
      </BaseButton>
      <span class="font-semibold">{{ t('app.name') }}</span>
    </header>
    <aside
      id="app-sidebar"
      ref="sidebar"
      class="border-r bg-background max-md:fixed max-md:inset-x-0 max-md:top-14 max-md:bottom-0 max-md:z-10 max-md:overflow-y-auto md:sticky md:top-0 md:h-dvh"
      :class="navOpen ? '' : 'max-md:hidden'"
    >
      <AppSidebar />
    </aside>
    <main id="main" tabindex="-1" class="min-w-0 p-4 outline-none md:p-8" :inert="navOpen">
      <slot />
    </main>
  </div>
</template>
