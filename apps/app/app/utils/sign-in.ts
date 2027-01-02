// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

type SignIn = Schemas['RunnerSignIn']
type AgentType = Schemas['AgentType']

/** The badge of a capacity. `apiKey` is its own kind and never reads as a subscription. */
export type SignInBadge = 'signedIn' | 'signedInKey' | 'signedOut' | 'unknown' | 'checking'

/** The text of each badge, as a message key. */
export const signInKeys: Record<SignInBadge, string> = {
  signedIn: 'runner.signIn.signedIn',
  signedInKey: 'runner.signIn.signedInKey',
  signedOut: 'runner.signIn.signedOut',
  unknown: 'runner.signIn.unknown',
  checking: 'runner.signIn.badgeChecking',
}

export function signInBadge(signIn: SignIn | null | undefined): SignInBadge {
  if (!signIn) return 'unknown'
  // The stored state is an old one until the runner answered.
  if (signIn.checking) return 'checking'
  if (signIn.state === 'signed_out') return 'signedOut'
  if (signIn.state === 'signed_in') return signIn.kind === 'api_key' ? 'signedInKey' : 'signedIn'
  return 'unknown'
}

export function codexSignOut(agentType: AgentType, signIn: SignIn | null | undefined) {
  if (agentType !== 'codex' || signInBadge(signIn) !== 'signedOut') return null
  if (signIn?.reason === 'incomplete_credentials') return 'runner.signIn.incomplete'
  if (signIn?.reason === 'not_signed_in') return 'runner.signIn.rejected'
  return null
}

/** A further account on a runner that is too old to use it: signing in there does not help. */
export function runnerOutdated(signIn: SignIn | null | undefined): boolean {
  return signIn?.reason === 'runner_outdated'
}

/** The badge variant: green is not part of the palette, so a good state is the neutral one. */
export function signInVariant(badge: SignInBadge): 'secondary' | 'destructive' | 'outline' {
  if (badge === 'signedOut') return 'destructive'
  if (badge === 'unknown' || badge === 'checking') return 'outline'
  return 'secondary'
}

/** A sign-in that ends within this many days shows a warning. */
export const signInWarnDays = 3

export interface SignInEnd {
  /** The date as an ISO time, for the formatter. */
  at: string
  /** True within three days of the end, and after it. */
  warn: boolean
}

/** The end of a sign-in, or `null` when the program names none or the host is not signed in. */
export function signInEnd(signIn: SignIn | null | undefined, now: number = Date.now()): SignInEnd | null {
  if (!signIn || signIn.state !== 'signed_in' || !signIn.ends_at) return null
  const left = new Date(signIn.ends_at).getTime() - now
  return { at: signIn.ends_at, warn: left <= signInWarnDays * 86_400_000 }
}

/** The agent types that sign in from the app. The others need a command on the host. */
const appSignIn: readonly AgentType[] = ['codex']

export function signsInFromApp(agentType: AgentType): boolean {
  return appSignIn.includes(agentType)
}

/** A runner can hold several accounts of these programs, each with a login of its own. */
export function severalAccounts(agentType: AgentType): boolean {
  return agentType === 'claude' || agentType === 'codex'
}

/** The command the person runs on the host, as the user of the runner. `null` for a program without a login. */
export function hostCommand(agentType: AgentType): string | null {
  if (agentType === 'claude') return 'claude auth login'
  if (agentType === 'antigravity') return 'agy login --no-browser'
  return null
}

/**
 * A command on a host that windkraft set up, where the runner runs as the user windkraft. For the default
 * login it equals the one of `SignInCommands` in `internal/hosts/setup/setup.go`.
 */
export function setupHostCommand(command: string | null | undefined): string | null {
  return command ? `sudo -u windkraft -i ${command}` : null
}

/** The state of a sign-in that is over. */
export function signInEnded(state: Schemas['SignIn']['state']): boolean {
  return state !== 'starting' && state !== 'waiting'
}

/** Whole seconds left until `expiresAt`, never below zero. */
export function secondsLeft(expiresAt: string, now: number = Date.now()): number {
  return Math.max(0, Math.ceil((new Date(expiresAt).getTime() - now) / 1000))
}

/** `m:ss` of a number of seconds. */
export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds))
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
}
