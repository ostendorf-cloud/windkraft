/** Settings that differ per deployment. They load at start from `/config.json`. */
export interface RuntimeSettings {
  /** Origin of the API, for example `https://api.example.com`. No path. */
  api_url: string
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
  return { api_url: url.origin }
}

/** Loads and checks `/config.json`. The browser must not serve it from a cache. */
export async function loadSettings(
  fetchImpl: typeof fetch = fetch,
  path = '/config.json',
): Promise<RuntimeSettings> {
  const response = await fetchImpl(path, { cache: 'no-store' })
  if (!response.ok) {
    throw new SettingsError(`config.json answered with status ${response.status}`)
  }
  return parseSettings(await response.json())
}
