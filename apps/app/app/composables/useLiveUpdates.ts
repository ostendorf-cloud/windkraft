import { useQueryCache } from '@pinia/colada'

/**
 * Opens the event stream of the API and keeps the queries current. Events of a
 * short window invalidate their queries once. After a reconnect everything is
 * read again, because the stream has no replay. When the stream keeps failing,
 * the session is checked: a person without a session goes to the login page.
 * Call it once, in the shell.
 */
export function useLiveUpdates() {
  const { $settings, $i18n } = useNuxtApp()
  const queryCache = useQueryCache()
  const session = useSessionStore()
  let stream: EventStream | null = null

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

  onMounted(() => {
    stream = createEventStream({
      url: `${$settings.api_url}/api/v1/events`,
      open: (url) => new EventSource(url, { withCredentials: true }),
      onEvents: (names) => {
        for (const root of queryKeysForEvents(names)) {
          void queryCache.invalidateQueries({ key: [root] })
        }
      },
      onReconnect: () => {
        void queryCache.invalidateQueries()
      },
      onTrouble: () => {
        void recheckSession()
      },
    })
    stream.start()
  })

  onBeforeUnmount(() => {
    stream?.stop()
    stream = null
  })
}
