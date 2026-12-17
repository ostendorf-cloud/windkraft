import type { Settings } from './settings'

// The settings that the operator sets when the image runs, and not when it is built. The file
// server generates /site-config.json from its environment. The page reads it after it has loaded.
// A value that is absent leaves what the build wrote. The canonical and alternate links, the
// sitemap and robots.txt are not here: they are written into the pages at build time.

export const siteConfigPath = '/site-config.json'

export interface RuntimeLinks {
  docsUrl?: string
  repositoryUrl?: string
  imprintUrl?: string
  privacyUrl?: string
}

const fields = {
  docs_url: 'docsUrl',
  repository_url: 'repositoryUrl',
  imprint_url: 'imprintUrl',
  privacy_url: 'privacyUrl',
} as const satisfies Record<string, keyof RuntimeLinks>

// The address of a link that is shown. Only http and https count: anything else is dropped.
function link(value: unknown): string | undefined {
  if (typeof value !== 'string' || value.trim() === '') return undefined
  try {
    const url = new URL(value)
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : undefined
  } catch {
    return undefined
  }
}

/** Reads the parsed content of /site-config.json. Unknown keys and bad values are dropped. */
export function parseSiteConfig(value: unknown): RuntimeLinks {
  if (typeof value !== 'object' || value === null) return {}
  const source = value as Record<string, unknown>
  const result: RuntimeLinks = {}
  for (const [key, field] of Object.entries(fields)) {
    const href = link(source[key])
    if (href === undefined) continue
    // An address of a site or a repository has no trailing slash. A legal page keeps its address.
    result[field] = field === 'docsUrl' || field === 'repositoryUrl' ? href.replace(/\/+$/, '') : href
  }
  return result
}

/** The build-time settings, with the run-time addresses of the links on top. */
export function applyRuntime(settings: Settings, runtime: RuntimeLinks): Settings {
  return {
    ...settings,
    docsUrl: runtime.docsUrl ?? settings.docsUrl,
    repositoryUrl: runtime.repositoryUrl ?? settings.repositoryUrl,
  }
}

/** Loads /site-config.json. A missing or broken file gives no settings: the page keeps its build. */
export async function loadSiteConfig(fetchImpl: typeof fetch = fetch): Promise<RuntimeLinks> {
  try {
    const response = await fetchImpl(siteConfigPath, { cache: 'no-store' })
    if (!response.ok) return {}
    return parseSiteConfig(await response.json())
  } catch {
    return {}
  }
}
