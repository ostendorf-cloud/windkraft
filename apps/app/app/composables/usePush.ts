/**
 * "Notify me on this device". The browser asks for the permission only after the person turns the setting
 * on. The subscription uses the public key of the API and is sent with the current locale. Turning the
 * setting off deletes the subscription on the server and in the browser.
 */
export function usePush() {
  const { $api } = useNuxtApp()
  const { locale } = useI18n()
  const session = useSessionStore()

  const state = ref<PushState>('off')
  const busy = ref(false)
  const failed = ref(false)
  let key: string | null = null

  const environment = (): PushEnvironment => ({
    hasServiceWorker: 'serviceWorker' in navigator,
    hasPushManager: 'PushManager' in window,
    hasNotification: 'Notification' in window,
    permission: 'Notification' in window ? Notification.permission : 'unavailable',
  })

  async function registration(): Promise<ServiceWorkerRegistration> {
    await navigator.serviceWorker.register('/sw.js')
    return navigator.serviceWorker.ready
  }

  async function loadKey(): Promise<string | null> {
    try {
      const { data } = await $api.GET('/push/config')
      return data?.public_key || null
    } catch {
      // No key, or no answer: the setting says push is not configured.
      return null
    }
  }

  async function browserSubscription(): Promise<PushSubscription | null> {
    try {
      const existing = await navigator.serviceWorker.getRegistration('/sw.js')
      return (await existing?.pushManager.getSubscription()) ?? null
    } catch {
      return null
    }
  }

  /**
   * Removes the subscription of this device on the server and in the browser. Every step goes on when the
   * one before failed, so that a device never keeps a subscription it cannot reach. Returns whether the
   * server was reached, or had nothing to remove.
   */
  async function forget(): Promise<boolean> {
    let removed = true
    const stored = readStored(localStorage)
    if (stored) {
      try {
        await $api.DELETE('/push/subscriptions/{push_subscription_id}', {
          params: { path: { push_subscription_id: stored.id } },
        })
      } catch {
        removed = false
      }
    }
    writeStored(localStorage, null)
    try {
      await (await browserSubscription())?.unsubscribe()
    } catch {
      // The browser keeps it until the next try. The server no longer sends to it.
    }
    return removed
  }

  /** Reads what the browser and the API say. Call it when the setting shows. */
  async function refresh() {
    const env = environment()
    if (!env.hasServiceWorker || !env.hasPushManager || !env.hasNotification) {
      state.value = 'unsupported'
      return
    }
    key = await loadKey()
    let subscribed = (await browserSubscription()) != null
    // A subscription of another person on this device does not count and is removed.
    if (subscribed && isForeign(readStored(localStorage), session.user?.id)) {
      await forget()
      subscribed = false
    }
    state.value = pushState(environment(), key, subscribed)
  }

  async function enable() {
    failed.value = false
    busy.value = true
    try {
      // The question of the browser comes now, after the click, and not before.
      const permission = await Notification.requestPermission()
      if (permission !== 'granted') {
        state.value = pushState(environment(), key, false)
        return
      }
      const reg = await registration()
      if (!key) key = await loadKey()
      if (!key) {
        state.value = 'unconfigured'
        return
      }
      const subscription = await reg.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: keyToBytes(key),
      })
      const body = subscriptionBody(subscription.toJSON() as Record<string, never>, locale.value)
      if (!body) throw new Error('The subscription is incomplete')
      const { data } = await $api.POST('/push/subscriptions', { body })
      const user = session.user?.id
      if (data && user) writeStored(localStorage, { id: data.id, user })
      state.value = 'on'
    } catch {
      failed.value = true
      await refresh()
    } finally {
      busy.value = false
    }
  }

  async function disable() {
    failed.value = false
    busy.value = true
    try {
      await forget()
      state.value = 'off'
    } finally {
      busy.value = false
    }
  }

  /** Tells the server the language of this device again, after the person switched the language. */
  async function updateLocale() {
    const stored = readStored(localStorage)
    if (!stored || isForeign(stored, session.user?.id)) return
    const subscription = await browserSubscription()
    const body = subscription
      ? subscriptionBody(subscription.toJSON() as Record<string, never>, locale.value)
      : null
    if (!body) return
    try {
      // The same endpoint twice is one subscription, so this changes the language and nothing else.
      const { data } = await $api.POST('/push/subscriptions', { body })
      if (data) writeStored(localStorage, { id: data.id, user: stored.user })
    } catch {
      // The notification then comes in the old language until the next change.
    }
  }

  return { state, busy, failed, refresh, enable, disable, forget, updateLocale }
}
