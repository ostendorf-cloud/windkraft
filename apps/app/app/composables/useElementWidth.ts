// SPDX-License-Identifier: Elastic-2.0

/**
 * The width of an element in CSS pixels, kept up to date. It is the width of the layout, so a transform
 * such as the opening animation of a dialog does not change it. A hidden element keeps the last width.
 */
export function useElementWidth(element: Readonly<Ref<Element | null>>) {
  const width = ref(600)
  let observer: ResizeObserver | null = null
  onMounted(() => {
    if (!element.value) return
    observer = new ResizeObserver((entries) => {
      const measured = entries.at(-1)?.contentRect.width
      if (measured) width.value = measured
    })
    observer.observe(element.value)
  })
  onBeforeUnmount(() => observer?.disconnect())
  return width
}
