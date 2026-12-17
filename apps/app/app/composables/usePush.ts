/**
 * "Notify me on this device". The browser asks for the permission only after the person turns the setting
 * on. The subscription uses the public key of the API and is sent with the current locale. Turning the
 * setting off deletes the subscription on the server and in the browser.
 */
export function usePush() {
  const { $api } = useNuxtApp()
  const { locale } = useI18n()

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

  /** Reads what the browser and the API say. Call it when the setting shows. */
  async function refresh() {
    const env = environment()
    if (!env.hasServiceWorker || !env.hasPushManager || !env.hasNotification) {
      state.value = 'unsupported'
      return
    }
    key = await loadKey()
    let subscribed: boolean
    try {
      const existing = await navigator.serviceWorker.getRegistration('/sw.js')
      subscribed = (await existing?.pushManager.getSubscription()) != null
    } catch {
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
      writeStoredId(localStorage, data?.id ?? null)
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
      const id = readStoredId(localStorage)
      if (id)
        await $api.DELETE('/push/subscriptions/{push_subscription_id}', {
          params: { path: { push_subscription_id: id } },
        })
      writeStoredId(localStorage, null)
      const reg = await navigator.serviceWorker.getRegistration('/sw.js')
      await (await reg?.pushManager.getSubscription())?.unsubscribe()
      state.value = 'off'
    } catch {
      failed.value = true
      await refresh()
    } finally {
      busy.value = false
    }
  }

  return { state, busy, failed, refresh, enable, disable }
}
