// SPDX-License-Identifier: Elastic-2.0

/**
 * The marked bucket of a graph: pointer, touch and the arrow keys move it, Escape removes it. The graphs
 * of one page share the marked time, so all of them draw it at the same bucket.
 */
export function useChartMarker(
  buckets: MaybeRefOrGetter<readonly number[]>,
  marked: MaybeRefOrGetter<number | null>,
  mark: (at: number | null) => void,
  width: MaybeRefOrGetter<number>,
) {
  const index = computed(() => {
    const at = toValue(marked)
    const found = at === null ? -1 : toValue(buckets).indexOf(at)
    return found < 0 ? null : found
  })
  const set = (i: number | null) => mark(i === null ? null : (toValue(buckets)[i] ?? null))

  function point(event: PointerEvent) {
    const svg = event.currentTarget as SVGSVGElement
    // The matrix of the drawing turns the screen position into its units, wherever the drawing stands.
    const matrix = svg.getScreenCTM()
    if (!matrix) return
    const at = new DOMPoint(event.clientX, event.clientY).matrixTransform(matrix.inverse())
    set(bucketAt(at.x, toValue(buckets).length, toValue(width)))
  }

  function key(event: KeyboardEvent) {
    const last = toValue(buckets).length - 1
    if (last < 0) return
    const current = index.value
    const next: Record<string, number | null> = {
      ArrowLeft: current === null ? last : Math.max(0, current - 1),
      ArrowRight: current === null ? 0 : Math.min(last, current + 1),
      Home: 0,
      End: last,
      Escape: null,
    }
    if (!(event.key in next)) return
    event.preventDefault()
    set(next[event.key] ?? null)
  }

  return { index, point, key }
}
