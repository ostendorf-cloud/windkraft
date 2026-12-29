// SPDX-License-Identifier: Elastic-2.0

export default defineNuxtRouteMiddleware((to) => {
  if (to.path !== '/en-US' && !to.path.startsWith('/en-US/')) return

  // Keep one leading slash even when the prefix is followed by extra separators.
  // The router supplies the deployment base path.
  const path = '/' + to.path.slice('/en-US'.length).replace(/^[/\\]+/, '')
  return navigateTo({ path, query: to.query, hash: to.hash }, { replace: true })
})
