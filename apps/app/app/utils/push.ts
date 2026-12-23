// SPDX-License-Identifier: Elastic-2.0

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
  /** An iPhone or iPad gives web push only to an app on the Home Screen, and this one is not. */
  | 'install'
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
  /** `navigator.standalone`, which only Safari on an iPhone or iPad has. */
  standalone?: boolean
}

/** What the setting shows, from what the browser can do, what the API offers and what is subscribed. */
export function pushState(env: PushEnvironment, key: string | null, subscribed: boolean): PushState {
  if (!env.hasServiceWorker || !env.hasPushManager || !env.hasNotification) {
    return env.standalone === false ? 'install' : 'unsupported'
  }
  if (!key) return 'unconfigured'
  if (env.permission === 'denied') return 'denied'
  return subscribed ? 'on' : 'off'
}

export const storageKey = 'windkraft-push-subscription'

/** The subscription of this device: its id on the server and the person it belongs to. */
export interface StoredSubscription {
  id: string
  user: string
}

/** What this device stored. Storage may be blocked, then it is gone. */
export function readStored(storage: Pick<Storage, 'getItem'> | undefined): StoredSubscription | null {
  try {
    const raw = storage?.getItem(storageKey)
    if (!raw) return null
    const value = JSON.parse(raw) as Partial<StoredSubscription>
    return typeof value.id === 'string' && typeof value.user === 'string'
      ? { id: value.id, user: value.user }
      : null
  } catch {
    return null
  }
}

export function writeStored(
  storage: Pick<Storage, 'setItem' | 'removeItem'> | undefined,
  value: StoredSubscription | null,
) {
  try {
    if (value === null) storage?.removeItem(storageKey)
    else storage?.setItem(storageKey, JSON.stringify(value))
  } catch {
    // Without storage the setting still works, it only cannot delete the subscription on the server.
  }
}

/** Whether the subscription of this device belongs to somebody else than the person who is signed in. */
export function isForeign(stored: StoredSubscription | null, user: string | undefined): boolean {
  return stored === null || user === undefined || stored.user !== user
}
