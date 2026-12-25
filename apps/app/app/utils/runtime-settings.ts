// SPDX-License-Identifier: Elastic-2.0

/** Settings that differ per deployment. They load at start from `/config.json`. */
export interface RuntimeSettings {
  /** Address of the API, for example `https://api.example.com` or `https://example.com/api`. No trailing slash. */
  api_url: string
  /** Where the documentation site lives. Optional. Null means the documentation source on GitHub. */
  docs_url: string | null
  /** Where the operator hosts the imprint. Optional. Null means no link. */
  imprint_url: string | null
  /** Where the operator hosts the privacy policy. Optional. Null means no link. */
  privacy_url: string | null
}

/** The guide of the runner in the documentation source, until a documentation site is set. */
export const sourceRunnerGuideUrl =
  'https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/3.run-a-runner.md'

/** The address of the guide that sets up a runner. */
export function runnerGuideUrl(docsUrl: string | null): string {
  return docsUrl === null ? sourceRunnerGuideUrl : `${docsUrl}/guides/run-a-runner`
}

/** The guide to the orchestrator in the documentation source, until a documentation site is set. */
export const sourceOrchestratorGuideUrl =
  'https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/14.let-an-orchestrator-act.md'

/** The address of the guide that sets up a session outside as the orchestrator. */
export function orchestratorGuideUrl(docsUrl: string | null): string {
  return docsUrl === null ? sourceOrchestratorGuideUrl : `${docsUrl}/guides/let-an-orchestrator-act`
}

/** The guide to update an installation, in the documentation source. */
export const sourceUpgradeGuideUrl =
  'https://github.com/ostendorf-cloud/windkraft/blob/main/docs/05.operations/1.upgrade.md'

/** The address of the guide to update an installation. */
export function upgradeGuideUrl(docsUrl: string | null): string {
  return docsUrl === null ? sourceUpgradeGuideUrl : `${docsUrl}/operations/upgrade`
}

/** The guide to the GitHub App that reads branches and tags, in the documentation source. */
export const sourceTagCheckGuideUrl =
  'https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/14.watch-the-default-branch.md'

/** The address of the guide that sets up the comparison of releases with the Git tags. */
export function tagCheckGuideUrl(docsUrl: string | null): string {
  return docsUrl === null ? sourceTagCheckGuideUrl : `${docsUrl}/guides/watch-the-default-branch`
}

export class SettingsError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'SettingsError'
  }
}

/** Checks the parsed content of `config.json` and returns the settings. */
export function parseSettings(value: unknown): RuntimeSettings {
  if (typeof value !== 'object' || value === null) {
    throw new SettingsError('config.json must be a JSON object')
  }
  const apiUrl = (value as Record<string, unknown>).api_url
  if (typeof apiUrl !== 'string' || apiUrl.trim() === '') {
    throw new SettingsError('config.json needs the field api_url')
  }
  let url: URL
  try {
    url = new URL(apiUrl)
  } catch {
    throw new SettingsError('api_url in config.json is not a valid URL')
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    throw new SettingsError('api_url in config.json must start with http or https')
  }
  const docs = (value as Record<string, unknown>).docs_url
  let docsUrl: string | null = null
  if (docs !== undefined && docs !== null && docs !== '') {
    try {
      const parsed = new URL(String(docs))
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:')
        throw new SettingsError('docs_url in config.json must start with http or https')
      docsUrl = parsed.href.replace(/\/+$/, '')
    } catch (error) {
      if (error instanceof SettingsError) throw error
      throw new SettingsError('docs_url in config.json is not a valid URL')
    }
  }
  return {
    api_url: url.origin + url.pathname.replace(/\/+$/, ''),
    docs_url: docsUrl,
    imprint_url: optionalLink(value as Record<string, unknown>, 'imprint_url'),
    privacy_url: optionalLink(value as Record<string, unknown>, 'privacy_url'),
  }
}

/** An address the operator set for a link. Absent or empty gives null, so the page shows no link. */
function optionalLink(source: Record<string, unknown>, field: string): string | null {
  const raw = source[field]
  if (raw === undefined || raw === null || raw === '') return null
  let parsed: URL
  try {
    parsed = new URL(String(raw))
  } catch {
    throw new SettingsError(`${field} in config.json is not a valid URL`)
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new SettingsError(`${field} in config.json must start with http or https`)
  }
  return parsed.href
}

/**
 * Loads and checks `config.json`, which lives at the root of the app. `base` is the base path of the
 * app with a trailing slash. The browser must not serve the file from a cache.
 */
export async function loadSettings(fetchImpl: typeof fetch = fetch, base = '/'): Promise<RuntimeSettings> {
  const path = `${base}config.json`
  const response = await fetchImpl(path, { cache: 'no-store' })
  if (!response.ok) {
    throw new SettingsError(`config.json answered with status ${response.status}`)
  }
  return parseSettings(await response.json())
}
