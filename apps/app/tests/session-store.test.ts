// SPDX-License-Identifier: Elastic-2.0

import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@windkraft/api-client'
import { useSessionStore } from '../app/stores/session'

const user = { id: 'u1', github_login: 'octocat', avatar_url: 'https://x.test/a.png' }

function unauthenticated() {
  return new ApiError('unauthenticated', 401, 'No session', null)
}

describe('session store', () => {
  const api = { GET: vi.fn(), POST: vi.fn() }

  beforeEach(() => {
    setActivePinia(createPinia())
    api.GET.mockReset()
    api.POST.mockReset()
    vi.stubGlobal('useNuxtApp', () => ({ $api: api }))
  })
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('loads the user from GET /me once', async () => {
    api.GET.mockResolvedValue({ data: user })
    const session = useSessionStore()
    expect(await session.load()).toEqual(user)
    expect(await session.load()).toEqual(user)
    expect(api.GET).toHaveBeenCalledTimes(1)
    expect(api.GET).toHaveBeenCalledWith('/me')
  })

  it('shares one request between calls that run at the same time', async () => {
    api.GET.mockResolvedValue({ data: user })
    const session = useSessionStore()
    await Promise.all([session.load(), session.load()])
    expect(api.GET).toHaveBeenCalledTimes(1)
  })

  it('answers null without a session and remembers it', async () => {
    api.GET.mockRejectedValue(unauthenticated())
    const session = useSessionStore()
    expect(await session.load()).toBeNull()
    expect(session.loaded).toBe(true)
    await session.load()
    expect(api.GET).toHaveBeenCalledTimes(1)
  })

  it('passes on another error and asks again next time', async () => {
    api.GET.mockRejectedValueOnce(new ApiError('internal', 500, 'Broken', null))
    api.GET.mockResolvedValueOnce({ data: user })
    const session = useSessionStore()
    await expect(session.load()).rejects.toMatchObject({ code: 'internal' })
    expect(session.loaded).toBe(false)
    expect(await session.load()).toEqual(user)
  })

  it('asks again after clear', async () => {
    api.GET.mockResolvedValue({ data: user })
    const session = useSessionStore()
    await session.load()
    session.clear()
    expect(session.user).toBeNull()
    await session.load()
    expect(api.GET).toHaveBeenCalledTimes(2)
  })

  it('forgets the session after a sign-out', async () => {
    api.GET.mockResolvedValue({ data: user })
    api.POST.mockResolvedValue({})
    const session = useSessionStore()
    await session.load()
    await session.signOut()
    expect(api.POST).toHaveBeenCalledWith('/auth/logout')
    expect(session.user).toBeNull()
    expect(session.loaded).toBe(false)
  })

  it('keeps the session when the sign-out fails', async () => {
    api.GET.mockResolvedValue({ data: user })
    api.POST.mockRejectedValue(new Error('offline'))
    const session = useSessionStore()
    await session.load()
    await expect(session.signOut()).rejects.toThrow('offline')
    expect(session.user).toEqual(user)
  })
})
