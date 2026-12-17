import type { Schemas } from '@windkraft/api-client'

// The pure parts of web push in the app: the key, the subscription body and the stored id.

/** The VAPID key of the API, base64url, as the bytes the browser wants. */
export function keyToBytes(key: string): Uint8Array<ArrayBuffer> {
  const padded = key
    .replace(/-/g, '+')
    .replace(/_/g, '/')
    .padEnd(Math.ceil(key.length / 4) * 4, '=')
  const binary = atob(padded)
  const bytes = new Uint8Array(new ArrayBuffer(binary.length))
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i)
  return bytes
}

/** The body of `POST /push/subscriptions` from a subscription of the browser, or `null` when it lacks a part. */
export function subscriptionBody(
  subscription: { endpoint?: string; keys?: Record<string, string> },
  locale: string,
): Schemas['PushSubscriptionCreate'] | null {
  const { endpoint, keys } = subscription
  if (!endpoint || !keys?.p256dh || !keys.auth) return null
  return { endpoint, keys: { p256dh: keys.p256dh, auth: keys.auth }, locale }
}

export type PushState =
  /** This browser cannot do web push. */
  | 'unsupported'
  /** The API has no key, so the server does not send push. */
  | 'unconfigured'
  /** The person said no to notifications in the browser. */
  | 'denied'
  | 'off'
  | 'on'

export interface PushEnvironment {
  hasServiceWorker: boolean
  hasPushManager: boolean
  hasNotification: boolean
  permission: NotificationPermission | 'unavailable'
}

/** What the setting shows, from what the browser can do, what the API offers and what is subscribed. */
export function pushState(env: PushEnvironment, key: string | null, subscribed: boolean): PushState {
  if (!env.hasServiceWorker || !env.hasPushManager || !env.hasNotification) return 'unsupported'
  if (!key) return 'unconfigured'
  if (env.permission === 'denied') return 'denied'
  return subscribed ? 'on' : 'off'
}

export const storageKey = 'windkraft-push-subscription'

/** The id of the subscription of this device. Storage may be blocked, then it is gone. */
export function readStoredId(storage: Pick<Storage, 'getItem'> | undefined): string | null {
  try {
    return storage?.getItem(storageKey) ?? null
  } catch {
    return null
  }
}

export function writeStoredId(
  storage: Pick<Storage, 'setItem' | 'removeItem'> | undefined,
  id: string | null,
) {
  try {
    if (id === null) storage?.removeItem(storageKey)
    else storage?.setItem(storageKey, id)
  } catch {
    // Without storage the setting still works, it only cannot delete the subscription on the server.
  }
}
