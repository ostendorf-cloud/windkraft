// The links to the imprint and the privacy policy that the operator sets when the image runs. The
// file server generates /site-config.json from its environment, and the site reads it after it has
// loaded. No value means no link: the footer of duxt shows a link for each address it finds.

export const siteConfigPath = '/site-config.json'

export interface LegalLinks {
  imprint?: string
  privacyPolicy?: string
}

function link(value: unknown): string | undefined {
  if (typeof value !== 'string' || value.trim() === '') return undefined
  try {
    const url = new URL(value)
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : undefined
  } catch {
    return undefined
  }
}

/** Reads the parsed content of /site-config.json. A bad value is dropped, so no script address becomes a link. */
export function parseLegalLinks(value: unknown): LegalLinks {
  if (typeof value !== 'object' || value === null) return {}
  const source = value as Record<string, unknown>
  const result: LegalLinks = {}
  const imprint = link(source.imprint_url)
  const privacyPolicy = link(source.privacy_url)
  if (imprint !== undefined) result.imprint = imprint
  if (privacyPolicy !== undefined) result.privacyPolicy = privacyPolicy
  return result
}

/** Loads /site-config.json. A missing or broken file gives no links. */
export async function loadLegalLinks(fetchImpl: typeof fetch = fetch): Promise<LegalLinks> {
  try {
    const response = await fetchImpl(siteConfigPath, { cache: 'no-store' })
    if (!response.ok) return {}
    return parseLegalLinks(await response.json())
  } catch {
    return {}
  }
}
