import assert from 'node:assert/strict'
import { test } from 'node:test'
import { loadLegalLinks, parseLegalLinks } from '../app/utils/legal-settings.ts'

test('parseLegalLinks reads both addresses', () => {
  assert.deepEqual(
    parseLegalLinks({ imprint_url: 'https://example.com/imprint', privacy_url: 'https://example.com/p?x=1' }),
    { imprint: 'https://example.com/imprint', privacyPolicy: 'https://example.com/p?x=1' },
  )
})

test('parseLegalLinks gives nothing without values', () => {
  assert.deepEqual(parseLegalLinks({}), {})
  assert.deepEqual(parseLegalLinks({ imprint_url: '' }), {})
  assert.deepEqual(parseLegalLinks(null), {})
  assert.deepEqual(parseLegalLinks('text'), {})
})

test('parseLegalLinks drops an address that is not http or https', () => {
  assert.deepEqual(parseLegalLinks({ imprint_url: 'javascript:alert(1)', privacy_url: 'not a url' }), {})
})

test('loadLegalLinks asks without the cache and survives a missing file', async () => {
  let cache: RequestCache | undefined
  const ok = (async (_path: string, init?: RequestInit) => {
    cache = init?.cache
    return Response.json({ imprint_url: 'https://example.com/i' })
  }) as unknown as typeof fetch
  assert.deepEqual(await loadLegalLinks(ok), { imprint: 'https://example.com/i' })
  assert.equal(cache, 'no-store')
  assert.deepEqual(
    await loadLegalLinks((async () => new Response('', { status: 404 })) as unknown as typeof fetch),
    {},
  )
  assert.deepEqual(
    await loadLegalLinks((async () => {
      throw new TypeError('offline')
    }) as unknown as typeof fetch),
    {},
  )
})
