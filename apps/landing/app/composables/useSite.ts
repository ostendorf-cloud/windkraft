import { applyRuntime, type RuntimeLinks } from '../../shared/runtime'
import { docsLink, type Settings } from '../../shared/settings'
import { shotsFor } from '../../shared/shots'

// The settings of the build: shared/settings.ts. They are written into every page.
export function useSiteSettings(): Settings {
  return useRuntimeConfig().public as unknown as Settings
}

// What the operator set when the image runs. The prerendered page has none, and the page that the
// browser hydrates has none either, so both agree. The plugin site-settings.client.ts fills it
// after the page has loaded.
export function useRuntimeLinks() {
  return useState<RuntimeLinks>('runtime-links', () => ({}))
}

export function useSiteLinks() {
  const built = useSiteSettings()
  const runtime = useRuntimeLinks()
  const { locale } = useI18n()
  return computed(() => {
    const settings = applyRuntime(built, runtime.value)
    return {
      docs: docsLink(settings, locale.value),
      start: docsLink(settings, locale.value, '/getting-started'),
      security: docsLink(settings, locale.value, '/concepts/security-model'),
      repository: settings.repositoryUrl,
      licence: `${settings.repositoryUrl}/blob/main/LICENSE`,
      // The legal pages have no default: no address, no link.
      imprint: runtime.value.imprintUrl ?? null,
      privacy: runtime.value.privacyUrl ?? null,
    }
  })
}

export function useShots() {
  const { locale } = useI18n()
  return computed(() => shotsFor(locale.value))
}
