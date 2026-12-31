// SPDX-License-Identifier: Elastic-2.0

import { defineStore } from 'pinia'
import { ref } from 'vue'
import { ApiError, type Schemas } from '@windkraft/api-client'

// Client state of the session. Filled from GET /me.
export const useSessionStore = defineStore('session', () => {
  const user = ref<Schemas['CurrentUser'] | null>(null)
  const loaded = ref(false)
  let pending: Promise<Schemas['CurrentUser'] | null> | null = null

  async function fetchUser(): Promise<Schemas['CurrentUser'] | null> {
    const { $api } = useNuxtApp()
    try {
      const { data } = await $api.GET('/me')
      user.value = data ?? null
    } catch (error) {
      if (error instanceof ApiError && error.code === 'unauthenticated') {
        user.value = null
      } else {
        throw error
      }
    }
    loaded.value = true
    return user.value
  }

  /** Returns the user. Asks the API once, then answers from memory. */
  function load(): Promise<Schemas['CurrentUser'] | null> {
    if (loaded.value) return Promise.resolve(user.value)
    pending ??= fetchUser().finally(() => {
      pending = null
    })
    return pending
  }

  /** Forgets the session. The next navigation asks the API again. */
  function clear() {
    user.value = null
    loaded.value = false
  }

  /** Ends the session on the server, then forgets it. Throws when the server does not answer. */
  async function signOut() {
    const { $api } = useNuxtApp()
    await $api.POST('/auth/logout')
    clear()
  }

  return { user, loaded, load, clear, signOut }
})
