import { describe, expect, it } from 'vitest'
import { errorMessageKey } from '../app/utils/error-code'
import { loadSettings, parseSettings } from '../app/utils/runtime-settings'

describe('parseSettings', () => {
  it('reads the origin of the API', () => {
    expect(parseSettings({ api_url: 'https://api.example.com/some/path' })).toEqual({
      api_url: 'https://api.example.com',
    })
  })

  it.each([null, 'text', {}, { api_url: '' }, { api_url: 'not a url' }, { api_url: 'ftp://x.test' }])(
    'refuses %j',
    (value) => {
      expect(() => parseSettings(value)).toThrow()
    },
  )
})

describe('loadSettings', () => {
  it('loads config.json without the cache', async () => {
    let init: RequestInit | undefined
    const fetchMock = (async (_path: string, options?: RequestInit) => {
      init = options
      return Response.json({ api_url: 'http://127.0.0.1:8080' })
    }) as unknown as typeof fetch
    expect(await loadSettings(fetchMock)).toEqual({ api_url: 'http://127.0.0.1:8080' })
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
