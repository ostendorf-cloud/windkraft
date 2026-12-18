// SPDX-License-Identifier: Elastic-2.0

// Without a session every page goes to the login page of the active locale.
// When the API cannot be reached, a retry view replaces the page.
export default defineNuxtRouteMiddleware(async (to) => {
  const nuxtApp = useNuxtApp()
  // The settings failed to load. The error page of the app is already showing.
  if (!nuxtApp.$api) return
  const { $i18n } = nuxtApp
  const session = useSessionStore()
  const result = await guardSession(
    { path: to.path, fullPath: to.fullPath, query: to.query },
    {
      locale: $i18n.locale.value,
      locales: $i18n.locales.value.map((l) => (typeof l === 'string' ? l : l.code)),
      loadSession: () => session.load(),
    },
  )
  if (result === null) return
  if ('redirect' in result) return navigateTo(result.redirect)
  throw createError({ fatal: true, statusCode: 503, statusMessage: 'unreachable' })
})
