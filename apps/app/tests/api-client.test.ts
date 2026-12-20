// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it, vi } from 'vitest'
import { ApiError, createApiClient, toApiError } from '@windkraft/api-client'

function problem(status: number, code: string) {
  return new Response(JSON.stringify({ type: 'about:blank', title: 'Not allowed', status, code }), {
    status,
    headers: { 'Content-Type': 'application/problem+json' },
  })
}

describe('toApiError', () => {
  it('keeps the code of a Problem', () => {
    const error = toApiError(409, { type: 'about:blank', title: 'Stale', status: 409, code: 'conflict' })
    expect(error).toBeInstanceOf(ApiError)
    expect(error.code).toBe('conflict')
    expect(error.status).toBe(409)
    expect(error.problem?.title).toBe('Stale')
  })

  it('maps an unknown code to unknown', () => {
    const error = toApiError(400, { type: 'about:blank', title: 'New', status: 400, code: 'from_the_future' })
    expect(error.code).toBe('unknown')
  })

  it('maps a body that is no Problem by its status', () => {
    expect(toApiError(502, null).code).toBe('internal')
    expect(toApiError(418, 'text').code).toBe('unknown')
  })
})

describe('createApiClient', () => {
  it('sends credentials and reads the base URL from the settings', async () => {
    const fetchMock = vi.fn(async (_request: Request) =>
      Response.json({ id: 'u1', github_login: 'octocat', avatar_url: 'https://x.test/a.png' }),
    )
    const client = createApiClient('https://api.example.com/', {
      fetch: fetchMock as unknown as typeof fetch,
    })

    const { data } = await client.GET('/me')

    expect(data?.github_login).toBe('octocat')
    const request = fetchMock.mock.calls[0]?.[0]
    expect(request?.url).toBe('https://api.example.com/v1/me')
    expect(request?.credentials).toBe('include')
  })

  it('sends a list as one comma separated parameter', async () => {
    const fetchMock = vi.fn(async (_request: Request) => Response.json({ items: [], next_cursor: null }))
    const client = createApiClient('https://api.example.com', { fetch: fetchMock as unknown as typeof fetch })

    await client.GET('/tasks', { params: { query: { state: ['new', 'active'] } } })

    const request = fetchMock.mock.calls[0]?.[0]
    expect(new URL(request?.url ?? '').searchParams.getAll('state')).toEqual(['new,active'])
  })

  it('throws an ApiError with the code of a Problem answer', async () => {
    const client = createApiClient('https://api.example.com', {
      fetch: (async () => problem(403, 'origin_not_allowed')) as unknown as typeof fetch,
    })
    await expect(client.GET('/me')).rejects.toMatchObject({
      name: 'ApiError',
      code: 'origin_not_allowed',
      status: 403,
    })
  })

  it('reports an unauthenticated answer once', async () => {
    const onUnauthenticated = vi.fn()
    const client = createApiClient('https://api.example.com', {
      fetch: (async () => problem(401, 'unauthenticated')) as unknown as typeof fetch,
      onUnauthenticated,
    })
    await expect(client.GET('/inbox')).rejects.toMatchObject({ code: 'unauthenticated' })
    expect(onUnauthenticated).toHaveBeenCalledTimes(1)
  })
})
