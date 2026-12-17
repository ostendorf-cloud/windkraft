// The build-time settings of the landing page, in one place. The page, the sitemap and the
// canonical links read the addresses from here, and nothing else holds an address.

export const locales = ['en-US', 'de-DE'] as const
export type LocaleCode = (typeof locales)[number]
export const defaultLocale: LocaleCode = 'en-US'

export interface Settings {
  /** The public address of this site. Canonical links, alternate links and the sitemap carry it. */
  siteUrl: string
  /** The documentation site. The buttons and the links to the pages of the documentation use it. */
  docsUrl: string
  /** The web app. */
  appUrl: string
  /** The source repository. */
  repositoryUrl: string
}

const defaults: Settings = {
  siteUrl: 'https://windkraft.dev',
  docsUrl: 'https://docs.windkraft.dev',
  appUrl: 'https://app.windkraft.dev',
  repositoryUrl: 'https://github.com/ostendorf-cloud/windkraft',
}

// The environment variable of each setting.
export const variables: Record<keyof Settings, string> = {
  siteUrl: 'WINDKRAFT_LANDING_URL',
  docsUrl: 'WINDKRAFT_DOCS_URL',
  appUrl: 'WINDKRAFT_WEBAPP_URL',
  repositoryUrl: 'WINDKRAFT_REPOSITORY_URL',
}

/** Checks that a value is an http or https address and returns it without a trailing slash. */
export function normaliseUrl(name: string, value: string): string {
  let url: URL
  try {
    url = new URL(value)
  } catch {
    throw new Error(`${name} is not an address: ${value}`)
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    throw new Error(`${name} must start with http:// or https://: ${value}`)
  }
  if (url.search !== '' || url.hash !== '') {
    throw new Error(`${name} must have no query and no fragment: ${value}`)
  }
  return value.replace(/\/+$/, '')
}

/** Reads the settings from the environment of the build. An empty variable counts as unset. */
export function readSettings(env: Record<string, string | undefined>): Settings {
  const result = { ...defaults }
  for (const key of Object.keys(variables) as (keyof Settings)[]) {
    const name = variables[key]
    const value = env[name]?.trim()
    result[key] = normaliseUrl(name, value || defaults[key])
  }
  return result
}

/** The address of a page of the documentation. The German pages live below /de-DE. */
export function docsLink(settings: Settings, locale: string, path = ''): string {
  const prefix = locale === defaultLocale ? '' : `/${locale}`
  return `${settings.docsUrl}${prefix}${path}`
}

/** The address of this site in one locale. */
export function pageUrl(settings: Settings, locale: string): string {
  return `${settings.siteUrl}/${locale}`
}
