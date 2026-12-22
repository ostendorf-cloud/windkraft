// SPDX-License-Identifier: Elastic-2.0

/** The most characters of a search, as the API allows. */
export const maxSearchLength = 200

/** How long the typing rests before the search goes into the address. */
export const searchDelay = 300

/**
 * The search field of a page of tasks. The words live in the URL as `q`. The
 * first words add an entry to the history, so the back key leaves the search,
 * and every later change replaces it.
 */
export function useTaskSearch() {
  const route = useRoute()
  const router = useRouter()
  const param = useQueryParam('q')
  const path = route.path
  const text = ref(param.value ?? '')
  // The words this field last put into the address or took from it.
  let written = param.value ?? ''
  let timer: ReturnType<typeof setTimeout> | undefined

  function cancel() {
    clearTimeout(timer)
    timer = undefined
  }

  /** Puts the typed words into the address at once. */
  function commit() {
    cancel()
    // The route of this moment, so a filter changed while typing stays.
    if (route.path !== path) return
    const next = text.value.trim()
    const current = param.value ?? ''
    if (next === current) return
    written = next
    const to = { query: { ...route.query, q: next || undefined } }
    void (current === '' ? router.push(to) : router.replace(to))
  }

  function type(value: string) {
    text.value = value
    cancel()
    timer = setTimeout(commit, searchDelay)
  }

  function clear() {
    text.value = ''
    commit()
  }

  // Back, forward and links change the address: the field follows.
  watch(param, (value) => {
    if ((value ?? '') === written || route.path !== path) return
    cancel()
    written = value ?? ''
    text.value = written
  })
  onScopeDispose(cancel)

  return { text, type, commit, clear }
}
