// SPDX-License-Identifier: Elastic-2.0

import { createApiClient } from '@windkraft/api-client'

function pathOf(url: string): string {
  try {
    return new URL(url).pathname
  } catch {
    return ''
  }
}

// Loads /config.json before the app starts and builds the API client from it.
export default defineNuxtPlugin({
  name: 'windkraft-settings',
  async setup(nuxtApp) {
    let settings: RuntimeSettings
    try {
      settings = await loadSettings(fetch, useRuntimeConfig().app.baseURL)
    } catch (error) {
      throw createError({
        fatal: true,
        statusCode: 500,
        statusMessage: 'settings',
        message: error instanceof Error ? error.message : String(error),
      })
    }

    let leaving = false
    const api = createApiClient(settings.api_url, {
      onUnauthenticated(url) {
        // The session call handles its own answer. Any other call ends the session here.
        if (pathOf(url).endsWith('/me')) return
        // Several calls fail at once. One of them takes the person to the login page.
        if (leaving) return
        leaving = true
        // The session is gone. The notifications of this person must not go on arriving on this device.
        void unsubscribeBrowser()
        const session = useSessionStore(nuxtApp.$pinia)
        session.clear()
        const locale = nuxtApp.$i18n.locale.value
        const here = nuxtApp.$router.currentRoute.value.fullPath
        void Promise.resolve(navigateTo({ path: loginPath(locale), query: { return_to: here } })).finally(
          () => {
            leaving = false
          },
        )
      },
    })

    return { provide: { settings, api } }
  },
})
