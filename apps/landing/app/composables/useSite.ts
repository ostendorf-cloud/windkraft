// SPDX-License-Identifier: Elastic-2.0

import { docsLink, type Settings } from '../../shared/settings'
import { shotsFor, type View } from '../../shared/shots'

// The settings of the build: shared/settings.ts. They are written into every page. The file server
// writes the real addresses into the page when it starts, so the page a browser or a crawler gets
// is complete and the page the browser renders agrees with it.
export function useSiteSettings(): Settings {
  return useRuntimeConfig().public as unknown as Settings
}

// A link is null when its address is not set. Render optional links with v-for over one
// address or none. When the file server removes the element, the list comments stay in the
// HTML for Vue to hydrate. With v-if, Vue would expect a comment that the build never wrote.
export function useSiteLinks() {
  const settings = useSiteSettings()
  const { locale } = useI18n()
  return computed(() => {
    const repository = settings.repositoryUrl || null
    return {
      docs: docsLink(settings, locale.value),
      start: docsLink(settings, locale.value, '/getting-started'),
      comparison: docsLink(settings, locale.value, '/getting-started/comparison'),
      security: docsLink(settings, locale.value, '/concepts/security-model'),
      hosts: docsLink(settings, locale.value, '/guides/add-a-host-with-one-command'),
      programs: docsLink(settings, locale.value, '/reference/agent-programs'),
      usage: docsLink(settings, locale.value, '/guides/usage-and-budgets'),
      repository,
      license: repository ? `${repository}/blob/main/LICENSE` : null,
      // The legal pages have no default: no address, no link.
      imprint: settings.imprintUrl || null,
      privacy: settings.privacyUrl || null,
    }
  })
}

export function useShots(view: View) {
  const { locale } = useI18n()
  // The pictures are files of the site: their address starts with the base path.
  const base = useRuntimeConfig().app.baseURL.replace(/\/+$/, '')
  return computed(() => shotsFor(view, locale.value, base))
}
