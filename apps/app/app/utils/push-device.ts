// SPDX-License-Identifier: Elastic-2.0

import { ApiError } from '@windkraft/api-client'
import { isForeign, readStored, writeStored } from './push'

// The web push subscription of this device, apart from any component: the parts that must run when no
// menu is open. A subscription belongs to the person who made it. When somebody else is signed in, or the
// session ended, it must not stay on the device.

/** The subscription of the browser, or `null`. */
export async function browserSubscription(): Promise<PushSubscription | null> {
  try {
    const registration = await navigator.serviceWorker.getRegistration(useRuntimeConfig().app.baseURL)
    return (await registration?.pushManager.getSubscription()) ?? null
  } catch {
    return null
  }
}

/** Ends the subscription in the browser. The push service then refuses to deliver to it. */
export async function unsubscribeBrowser(): Promise<void> {
  try {
    await (await browserSubscription())?.unsubscribe()
  } catch {
    // The browser keeps it until the next try.
  }
}

interface Deleter {
  DELETE: (
    path: '/push/subscriptions/{push_subscription_id}',
    init: { params: { path: { push_subscription_id: string } } },
  ) => Promise<unknown>
}

/**
 * Removes the subscription of this device on the server and in the browser. The stored id stays until the
 * server confirmed the delete (or does not know the subscription any more), so that a failed delete
 * leaves a trace that a later run of this function can follow. The browser subscription ends in any case.
 * Returns whether the server side is done.
 */
export async function forgetSubscription(api: Deleter, storage: Storage | undefined): Promise<boolean> {
  let done = true
  const stored = readStored(storage)
  if (stored) {
    try {
      await api.DELETE('/push/subscriptions/{push_subscription_id}', {
        params: { path: { push_subscription_id: stored.id } },
      })
      writeStored(storage, null)
    } catch (error) {
      // 404: the server does not have it, so there is nothing to delete.
      if (error instanceof ApiError && error.status === 404) writeStored(storage, null)
      else done = false
    }
  }
  await unsubscribeBrowser()
  return done
}

/**
 * Checks the device once a person is signed in. A subscription of somebody else, or an id of a failed
 * delete, is removed. A subscription of this person stays.
 */
export async function reconcileSubscription(
  api: Deleter,
  storage: Storage | undefined,
  user: string | undefined,
): Promise<void> {
  if (!user) return
  const stored = readStored(storage)
  const subscribed = (await browserSubscription()) !== null
  if (!subscribed && stored === null) return
  if (isForeign(stored, user) || (stored !== null && !subscribed)) await forgetSubscription(api, storage)
}
