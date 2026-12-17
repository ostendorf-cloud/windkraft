import { describe, expect, it } from 'vitest'
import { applyRuntime, loadSiteConfig, parseSiteConfig } from '../shared/runtime'
import { readSettings } from '../shared/settings'

describe('parseSiteConfig', () => {
  it('reads the four addresses and drops a trailing slash of a site and a repository', () => {
    expect(
      parseSiteConfig({
        docs_url: 'https://docs.example.com/',
        repository_url: 'https://git.example.com/org/repo/',
        imprint_url: 'https://example.com/imprint',
        privacy_url: 'https://example.com/privacy/',
      }),
    ).toEqual({
      docsUrl: 'https://docs.example.com',
      repositoryUrl: 'https://git.example.com/org/repo',
      imprintUrl: 'https://example.com/imprint',
      privacyUrl: 'https://example.com/privacy/',
    })
  })

  it('gives nothing for an empty object, an empty value and something that is no object', () => {
    expect(parseSiteConfig({})).toEqual({})
    expect(parseSiteConfig({ imprint_url: '' })).toEqual({})
    expect(parseSiteConfig(null)).toEqual({})
    expect(parseSiteConfig('text')).toEqual({})
  })

  it('drops an address that is not http or https, so a script address never becomes a link', () => {
    expect(
      parseSiteConfig({
        imprint_url: 'javascript:alert(1)',
        privacy_url: 'not a url',
        docs_url: 'ftp://example.com',
      }),
    ).toEqual({})
  })

  it('ignores keys it does not know', () => {
    expect(
      parseSiteConfig({ api_url: 'https://api.example.com', imprint_url: 'https://e.example/i' }),
    ).toEqual({
      imprintUrl: 'https://e.example/i',
    })
  })
})

describe('applyRuntime', () => {
  const built = readSettings({})

  it('keeps the build where the settings name nothing', () => {
    expect(applyRuntime(built, {})).toEqual(built)
  })

  it('lets the settings of the running image win', () => {
    const settings = applyRuntime(built, {
      docsUrl: 'https://d.example.com',
      repositoryUrl: 'https://r.example.com',
    })
    expect(settings.docsUrl).toBe('https://d.example.com')
    expect(settings.repositoryUrl).toBe('https://r.example.com')
    expect(settings.siteUrl).toBe(built.siteUrl)
  })
})

describe('loadSiteConfig', () => {
  it('asks for the file without the cache', async () => {
    let init: RequestInit | undefined
    let path = ''
    const fetchMock = (async (url: string, options?: RequestInit) => {
      path = url
      init = options
      return Response.json({ imprint_url: 'https://e.example/i' })
    }) as unknown as typeof fetch
    expect(await loadSiteConfig(fetchMock)).toEqual({ imprintUrl: 'https://e.example/i' })
    expect(path).toBe('/site-config.json')
    expect(init?.cache).toBe('no-store')
  })

  it('gives nothing when the file is missing, not JSON or the request fails', async () => {
    expect(
      await loadSiteConfig((async () => new Response('', { status: 404 })) as unknown as typeof fetch),
    ).toEqual({})
    expect(await loadSiteConfig((async () => new Response('<html>')) as unknown as typeof fetch)).toEqual({})
    expect(
      await loadSiteConfig((async () => {
        throw new TypeError('offline')
      }) as unknown as typeof fetch),
    ).toEqual({})
  })
})
