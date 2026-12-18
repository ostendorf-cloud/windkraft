// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

export type User = Schemas['User']

export interface GuardDeps {
  /** The active locale code, for example `en-US`. */
  locale: string
  /** All locale codes the app serves. */
  locales: readonly string[]
  /** Returns the signed-in user, or `null` without a session. Throws for other errors. */
  loadSession: () => Promise<User | null>
}

export interface GuardTarget {
  path: string
  fullPath: string
  query: Record<string, unknown>
}

/** `null` lets the navigation pass. */
export type GuardResult = null | { redirect: string } | { unavailable: true }

/** The login path of a locale. */
export function loginPath(locale: string): string {
  return `/${locale}/login`
}

function isLoginPath(path: string, locales: readonly string[]): boolean {
  const lower = path.toLowerCase().replace(/\/+$/, '')
  return locales.some((code) => lower === loginPath(code).toLowerCase())
}

// eslint-disable-next-line no-control-regex
const controlCharacters = /[\u0000-\u001f\u007f]/
const base = 'http://app.invalid'

/**
 * A path of the app is safe to hand to the API as `return_to`: one leading
 * slash, no second slash or backslash, no control character, no login page.
 */
export function safeReturnPath(value: unknown, locales: readonly string[]): string | null {
  if (typeof value !== 'string' || value.length > 512) return null
  if (controlCharacters.test(value) || !/^\/([^/\\].*)?$/.test(value)) return null
  let url: URL
  try {
    url = new URL(value, base)
  } catch {
    return null
  }
  if (url.origin !== base) return null
  if (isLoginPath(url.pathname, locales)) return null
  return value
}

function firstString(value: unknown): string | null {
  const first = Array.isArray(value) ? value[0] : value
  return typeof first === 'string' && first !== '' ? first : null
}

/** The path and query of a page without its `error` parameter. */
function withoutError(fullPath: string): string {
  const url = new URL(fullPath, base)
  url.searchParams.delete('error')
  return `${url.pathname}${url.search}${url.hash}`
}

/**
 * Decides where a navigation goes. Without a session every page except the
 * login page goes to the login page, and an `error` parameter of the server
 * goes along, on any path. A person with a session who opens the login page
 * goes on to the page they came from. When the session call fails for another
 * reason than a missing session, the answer is `unavailable`.
 */
export async function guardSession(to: GuardTarget, deps: GuardDeps): Promise<GuardResult> {
  let user: User | null
  try {
    user = await deps.loadSession()
  } catch {
    return { unavailable: true }
  }

  if (isLoginPath(to.path, deps.locales)) {
    if (user) {
      const back = safeReturnPath(firstString(to.query.return_to), deps.locales)
      return { redirect: back ?? `/${deps.locale}/inbox` }
    }
    return null
  }
  if (user) return null

  const login = new URLSearchParams()
  login.set('return_to', safeReturnPath(withoutError(to.fullPath), deps.locales) ?? `/${deps.locale}/inbox`)
  const error = firstString(to.query.error)
  if (error) login.set('error', error)
  return { redirect: `${loginPath(deps.locale)}?${login.toString()}` }
}
