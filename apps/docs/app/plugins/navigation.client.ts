// SPDX-License-Identifier: Elastic-2.0

export default defineNuxtPlugin((app) => {
  const { locale } = app.$i18n
  let previous = locale.value

  app.hook('page:finish', async () => {
    if (locale.value === previous) return
    previous = locale.value

    // duxt 0.29 can cache the old titles under the new locale's key before its
    // navigation source updates. Wait for that update and refresh only duxt's trees.
    await nextTick()
    const keys = Object.keys(app.payload.data).filter((key) => key.startsWith('duxt-navigation-'))
    if (keys.length) await app.runWithContext(() => refreshNuxtData(keys))
  })
})
