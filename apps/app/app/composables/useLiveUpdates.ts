// SPDX-License-Identifier: Elastic-2.0

import { useQueryCache } from '@pinia/colada'

// There is one stream per page, however often the shell mounts.
let current: EventStream | null = null

/**
 * Opens the event stream of the API and keeps the queries current. Events of a
 * short window invalidate their queries once. Each time the stream opens, the
 * first time included, everything is read again, because the stream has no
 * replay. A read in flight is aborted, so an old answer cannot win. When the stream keeps failing,
 * the session is checked: a person without a session goes to the login page.
 *
 * A page that goes into the back/forward cache closes its stream on `pagehide`
 * and opens it again on `pageshow`. Open streams of pages that nobody sees would
 * use up the few connections a browser allows per host.
 * Call it once, in the shell.
 */
export function useLiveUpdates() {
  const { $settings, $i18n } = useNuxtApp()
  const queryCache = useQueryCache()
  const session = useSessionStore()

  async function recheckSession() {
    session.clear()
    try {
      if ((await session.load()) === null) {
        await navigateTo(loginPath($i18n.locale.value))
      }
    } catch {
      // The API is not reachable. The stream keeps trying.
    }
  }

  function open() {
    current?.stop()
    current = createEventStream({
      url: `${$settings.api_url}/v1/events`,
      open: (url) => new EventSource(url, { withCredentials: true }),
      onEvents: (names) => {
        if (needsResync(names)) {
          void queryCache.invalidateQueries()
          return
        }
        for (const root of queryKeysForEvents(names)) {
          void queryCache.invalidateQueries({ key: [root] })
        }
      },
      onConnect: () => {
        void queryCache.invalidateQueries()
      },
      onTrouble: () => {
        void recheckSession()
      },
    })
    current.start()
  }

  function close() {
    current?.stop()
    current = null
  }

  function onPageShow(event: PageTransitionEvent) {
    // A page that comes back from the cache has missed events: read everything again.
    if (!event.persisted || current) return
    open()
    void queryCache.invalidateQueries()
  }

  onMounted(() => {
    open()
    window.addEventListener('pagehide', close)
    window.addEventListener('pageshow', onPageShow)
  })

  onBeforeUnmount(() => {
    window.removeEventListener('pagehide', close)
    window.removeEventListener('pageshow', onPageShow)
    close()
  })
}
