// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { guardSession, safeReturnPath, type User } from '../app/utils/session-guard'

const locales = ['en-US', 'de-DE']
const user: User = { id: 'u1', github_login: 'octocat', avatar_url: 'https://x.test/a.png' }

function deps(session: User | null | Error, locale = 'en-US') {
  return {
    locale,
    locales,
    loadSession: async () => {
      if (session instanceof Error) throw session
      return session
    },
  }
}

function target(path: string, query: Record<string, unknown> = {}) {
  return { path, fullPath: path, query }
}

describe('guardSession', () => {
  it('lets a person with a session through', async () => {
    expect(await guardSession(target('/en-US/tasks'), deps(user))).toBeNull()
  })

  it('sends a person without a session to the login page of the locale, with the path to come back to', async () => {
    const result = await guardSession(target('/de-DE/tasks'), deps(null, 'de-DE'))
    expect(result).toEqual({ redirect: '/de-DE/login?return_to=%2Fde-DE%2Ftasks' })
  })

  it('keeps the query of the page in the return path', async () => {
    const result = await guardSession(
      { path: '/en-US/tasks', fullPath: '/en-US/tasks?state=active', query: { state: 'active' } },
      deps(null),
    )
    expect(result).toEqual({ redirect: '/en-US/login?return_to=%2Fen-US%2Ftasks%3Fstate%3Dactive' })
  })

  it('passes an error of a failed sign-in on to the login page and strips it from the return path', async () => {
    const result = await guardSession(
      {
        path: '/en-US/tasks',
        fullPath: '/en-US/tasks?state=active&error=login_not_allowed',
        query: { state: 'active', error: 'login_not_allowed' },
      },
      deps(null),
    )
    expect(result).toEqual({
      redirect: '/en-US/login?return_to=%2Fen-US%2Ftasks%3Fstate%3Dactive&error=login_not_allowed',
    })
  })

  it('picks up the error on the root of a locale', async () => {
    const result = await guardSession(
      { path: '/en-US', fullPath: '/en-US?error=origin_not_allowed', query: { error: 'origin_not_allowed' } },
      deps(null),
    )
    expect(result).toEqual({ redirect: '/en-US/login?return_to=%2Fen-US&error=origin_not_allowed' })
  })

  it('ignores an error parameter when there is a session', async () => {
    expect(await guardSession(target('/en-US/tasks', { error: 'x' }), deps(user))).toBeNull()
  })

  it('shows the login page to a person without a session', async () => {
    expect(await guardSession(target('/en-US/login', { error: 'login_not_allowed' }), deps(null))).toBeNull()
  })

  it('compares the login path without regard to case and a trailing slash', async () => {
    expect(await guardSession(target('/en-US/LOGIN/'), deps(null))).toBeNull()
  })

  it('sends a person with a session away from the login page', async () => {
    expect(await guardSession(target('/en-US/login'), deps(user))).toEqual({ redirect: '/en-US/inbox' })
    expect(await guardSession(target('/en-US/login', { return_to: '/en-US/tasks' }), deps(user))).toEqual({
      redirect: '/en-US/tasks',
    })
  })

  it('does not follow an unsafe return path after the login', async () => {
    const result = await guardSession(target('/en-US/login', { return_to: '//evil.test' }), deps(user))
    expect(result).toEqual({ redirect: '/en-US/inbox' })
  })

  it('reports an API that cannot be reached, on a page', async () => {
    expect(await guardSession(target('/en-US/inbox'), deps(new Error('offline')))).toEqual({
      unavailable: true,
    })
  })

  it('reports an API that cannot be reached, on the login page', async () => {
    expect(await guardSession(target('/en-US/login'), deps(new Error('offline')))).toEqual({
      unavailable: true,
    })
  })
})

describe('safeReturnPath', () => {
  it('accepts a path of the app', () => {
    expect(safeReturnPath('/en-US/tasks?state=done', locales)).toBe('/en-US/tasks?state=done')
  })

  it.each([
    'https://evil.test',
    '//evil.test',
    '/\\evil.test',
    '/\t/evil.test',
    '/en-US/tasks\nSet-Cookie: x',
    '/en-US/\u0000',
    'tasks',
    '',
    42,
    null,
    '/en-US/login',
    '/EN-us/LOGIN',
  ])('refuses %j', (value) => {
    expect(safeReturnPath(value, locales)).toBeNull()
  })
})
