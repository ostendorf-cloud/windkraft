// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { errorMessageKey } from '../app/utils/error-code'
import {
  loadSettings,
  parseSettings,
  runnerGuideUrl,
  sourceRunnerGuideUrl,
  sourceUpgradeGuideUrl,
  upgradeGuideUrl,
} from '../app/utils/runtime-settings'

describe('parseSettings', () => {
  it('reads the origin of the API', () => {
    expect(parseSettings({ api_url: 'https://api.example.com/some/path/' })).toEqual({
      api_url: 'https://api.example.com/some/path',
      docs_url: null,
      imprint_url: null,
      privacy_url: null,
    })
  })

  it.each([null, 'text', {}, { api_url: '' }, { api_url: 'not a url' }, { api_url: 'ftp://x.test' }])(
    'refuses %j',
    (value) => {
      expect(() => parseSettings(value)).toThrow()
    },
  )
})

describe('docs_url', () => {
  const api = { api_url: 'https://api.example.com' }

  it('is not set by default', () => {
    expect(parseSettings(api).docs_url).toBeNull()
  })

  it('points the guide at the source on GitHub until it is set, then at the site', () => {
    expect(runnerGuideUrl(null)).toBe(sourceRunnerGuideUrl)
    expect(runnerGuideUrl('https://docs.example.com')).toBe('https://docs.example.com/guides/run-a-runner')
    expect(upgradeGuideUrl(null)).toBe(sourceUpgradeGuideUrl)
    expect(upgradeGuideUrl('https://docs.example.com')).toBe('https://docs.example.com/operations/upgrade')
  })

  it('takes a docs address from the settings, without a trailing slash', () => {
    expect(parseSettings({ ...api, docs_url: 'https://docs.example.com/guide/' }).docs_url).toBe(
      'https://docs.example.com/guide',
    )
  })

  it.each(['not a url', 'ftp://x.test/docs'])('refuses %j', (value) => {
    expect(() => parseSettings({ ...api, docs_url: value })).toThrow('docs_url')
  })

  it('treats an empty docs_url as not set', () => {
    expect(parseSettings({ ...api, docs_url: '' }).docs_url).toBeNull()
  })
})

describe('imprint_url and privacy_url', () => {
  const api = { api_url: 'https://api.example.com' }

  it('show no link by default', () => {
    const settings = parseSettings(api)
    expect(settings.imprint_url).toBeNull()
    expect(settings.privacy_url).toBeNull()
  })

  it('take an address from the settings', () => {
    const settings = parseSettings({
      ...api,
      imprint_url: 'https://example.com/imprint',
      privacy_url: 'https://example.com/privacy?lang=en',
    })
    expect(settings.imprint_url).toBe('https://example.com/imprint')
    expect(settings.privacy_url).toBe('https://example.com/privacy?lang=en')
  })

  it('treat an empty value as not set', () => {
    expect(parseSettings({ ...api, imprint_url: '', privacy_url: null }).imprint_url).toBeNull()
  })

  it.each(['not a url', 'javascript:alert(1)', 'ftp://x.test/legal'])('refuse %j', (value) => {
    expect(() => parseSettings({ ...api, privacy_url: value })).toThrow('privacy_url')
    expect(() => parseSettings({ ...api, imprint_url: value })).toThrow('imprint_url')
  })
})

describe('loadSettings', () => {
  it('loads config.json without the cache', async () => {
    let init: RequestInit | undefined
    const fetchMock = (async (_path: string, options?: RequestInit) => {
      init = options
      return Response.json({ api_url: 'http://127.0.0.1:8080' })
    }) as unknown as typeof fetch
    expect(await loadSettings(fetchMock)).toEqual({
      api_url: 'http://127.0.0.1:8080',
      docs_url: null,
      imprint_url: null,
      privacy_url: null,
    })
    expect(init?.cache).toBe('no-store')
  })

  it('fails when the file is missing', async () => {
    const fetchMock = (async () => new Response('', { status: 404 })) as unknown as typeof fetch
    await expect(loadSettings(fetchMock)).rejects.toThrow('404')
  })
})

describe('errorMessageKey', () => {
  it('maps a known code to its message', () => {
    expect(errorMessageKey('login_not_allowed')).toBe('errors.code.login_not_allowed')
  })

  it('maps an unknown or empty code to the generic message', () => {
    expect(errorMessageKey('weird')).toBe('errors.code.unknown')
    expect(errorMessageKey(null)).toBe('errors.code.unknown')
  })
})
