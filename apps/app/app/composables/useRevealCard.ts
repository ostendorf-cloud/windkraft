// SPDX-License-Identifier: Elastic-2.0

// What a person does to move or use the page. After the first of these the page stays where it is.
const personEvents = ['wheel', 'touchmove', 'pointerdown', 'keydown'] as const

/**
 * Scrolls to the card that the hash names. The cards load their data after the page opens, so a card
 * moves, and a section of one appears late: it is scrolled to again whenever `panels` changes its size,
 * until the person does something.
 */
export function useRevealCard(panels: Readonly<Ref<HTMLElement | null>>) {
  const route = useRoute()
  let stop: (() => void) | undefined

  function start() {
    stop?.()
    const card = settingsCard(route.hash)
    const element = panels.value
    if (!card || !element) return
    // The first call comes right after `observe`.
    const observer = new ResizeObserver(() =>
      document.getElementById(card)?.scrollIntoView({ block: 'start' }),
    )
    const end = () => {
      observer.disconnect()
      for (const event of personEvents) window.removeEventListener(event, end, true)
      stop = undefined
    }
    for (const event of personEvents) window.addEventListener(event, end, { capture: true, passive: true })
    observer.observe(element)
    stop = end
  }

  onMounted(start)
  watch(() => route.hash, start, { flush: 'post' })
  onBeforeUnmount(() => stop?.())
}
