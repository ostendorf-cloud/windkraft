import { docsLink, type Settings } from '../../shared/settings'
import { shotsFor } from '../../shared/shots'

// Every address of the page comes from here. They are build-time settings: shared/settings.ts.
export function useSiteSettings(): Settings {
  return useRuntimeConfig().public as unknown as Settings
}

export function useSiteLinks() {
  const settings = useSiteSettings()
  const { locale } = useI18n()
  return computed(() => ({
    docs: docsLink(settings, locale.value),
    start: docsLink(settings, locale.value, '/getting-started'),
    security: docsLink(settings, locale.value, '/concepts/security-model'),
    repository: settings.repositoryUrl,
    licence: `${settings.repositoryUrl}/blob/main/LICENSE`,
    app: settings.appUrl,
  }))
}

export function useShots() {
  const { locale } = useI18n()
  return computed(() => shotsFor(locale.value))
}
