// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { budgetBody, budgetDrafts, type BudgetProblem } from './usage-report'

// What the section "Accounts and sign-in" of a host shows about its runner. The verdict follows the
// scheduler: internal/engine/eligibility.go and scheduler.go.

type Runner = Schemas['Runner']
type Capacity = Schemas['RunnerCapacityState']
type Account = Schemas['ProviderAccount']
type Budget = Schemas['Budget']

/** The value of the select for a new account. No account name can hold a plus sign. */
export const newAccount = '+new'

/** The accounts a capacity can use: an account belongs to one program. */
export function accountOptions(agentType: Schemas['AgentType'], accounts: readonly Account[]): Account[] {
  return accounts.filter((account) => account.provider === agentType)
}

/**
 * What the select starts with: the account of the capacity, else the only account of the program, else a
 * new one when there is none. With several accounts the person chooses, so nothing is selected.
 */
export function preselectAccount(capacity: Capacity, accounts: readonly Account[]): string {
  const options = accountOptions(capacity.agent_type, accounts)
  if (options.some((account) => account.name === capacity.account)) return capacity.account!
  if (options.length === 1) return options[0]!.name
  return options.length === 0 ? newAccount : ''
}

/** Whether an account of this kind still needs a budget: one that pays per use starts no run without. */
export function needsBudget(
  billing: Schemas['ProviderBilling'],
  account: string,
  budgets: readonly Budget[],
): boolean {
  return (
    billing === 'api' &&
    !budgets.some(
      (budget) => budget.account === account && (budget.daily_usd !== null || budget.monthly_usd !== null),
    )
  )
}

/**
 * The body of `PUT /budgets` with the budget of one account added. That call replaces the whole list, so
 * every other budget stays in it.
 */
export function budgetsWith(
  budgets: readonly Budget[],
  account: string,
  amounts: { daily: string; monthly: string },
): { body: Schemas['BudgetUpdate'][]; problem: BudgetProblem | null } {
  const drafts = budgetDrafts(
    budgets.filter(
      (budget) => budget.account !== account && (budget.daily_usd !== null || budget.monthly_usd !== null),
    ),
  )
  drafts.push({ account, ...amounts })
  const { body, errors } = budgetBody(drafts)
  return { body, problem: errors[drafts.length - 1] ?? null }
}

/** Why the runner takes no run at all. */
export type RunnerMissing = 'disabled' | 'outsideHours' | 'disconnected' | 'notReady' | 'refused'

export function runnerMissing(runner: Runner, now: number = Date.now()): RunnerMissing[] {
  const out: RunnerMissing[] = []
  if (!runner.enabled) out.push('disabled')
  else if (runner.outside_hours_until) out.push('outsideHours')
  if (!runner.connected) out.push('disconnected')
  if (runner.not_ready) out.push('notReady')
  if (runner.refused && new Date(runner.refused.until).getTime() > now) out.push('refused')
  return out
}

/** Why one program takes no run. The values after `signInKind` are the `blocked_by` of its account. */
export type ProgramMissing =
  'notFound' | 'noSlots' | 'noAccount' | 'signedOut' | 'signInKind' | NonNullable<Account['blocked_by']>

/** OpenCode has no login of its own: there is nothing to sign in to. */
export function hasSignIn(agentType: Schemas['AgentType']): boolean {
  return agentType !== 'opencode'
}

function kindMismatch(billing: Schemas['ProviderBilling'], signIn: Schemas['RunnerSignIn']): boolean {
  if (signIn.state !== 'signed_in') return false
  return (
    (billing === 'subscription' && signIn.kind === 'api_key') ||
    (billing === 'api' && signIn.kind === 'subscription')
  )
}

export interface ProgramState {
  capacity: Capacity
  /** The account on the capacity, or nothing when it has none. */
  account: Account | null
  missing: ProgramMissing[]
  /** `checking`: the answer of the runner is out. `unknown`: the runner cannot tell. `none`: else. */
  signIn: 'confirmed' | 'checking' | 'unknown' | 'none'
}

export function programMissing(
  runner: Runner | undefined,
  agent: Capacity['agent_type'],
  status: Capacity['sign_in'],
): boolean {
  if (status.reason === 'program_missing') return true
  return (
    !!runner?.agent_types &&
    (runner.last_seen_at != null || runner.agent_types.length > 0) &&
    !runner.agent_types.includes(agent)
  )
}

export function programState(runner: Runner, capacity: Capacity, accounts: readonly Account[]): ProgramState {
  const account = accounts.find((item) => item.name === capacity.account) ?? null
  const login = hasSignIn(capacity.agent_type)
  const checking = login && capacity.sign_in.checking
  const missing: ProgramMissing[] = []
  if (programMissing(runner, capacity.agent_type, capacity.sign_in)) missing.push('notFound')
  if (capacity.slots === 0) missing.push('noSlots')
  if (!account) missing.push('noAccount')
  // While a check runs, the stored state is an old one.
  if (login && !checking && !missing.includes('notFound')) {
    if (capacity.sign_in.state === 'signed_out') missing.push('signedOut')
    else if (account && kindMismatch(account.billing, capacity.sign_in)) missing.push('signInKind')
  }
  if (account?.blocked_by) missing.push(account.blocked_by)
  let signIn: ProgramState['signIn'] = 'none'
  if (checking) signIn = 'checking'
  else if (login && capacity.sign_in.state === 'signed_in') signIn = 'confirmed'
  else if (login && capacity.sign_in.state === 'unknown') signIn = 'unknown'
  return { capacity, account, missing, signIn }
}

export type Verdict = 'ready' | 'readyWithNotes' | 'checking' | 'notReady'

/** One ready program is enough, because the runner then gets work. */
export function verdict(runner: Runner, programs: readonly ProgramState[], now?: number): Verdict {
  if (runnerMissing(runner, now).length > 0) return 'notReady'
  const complete = programs.filter((program) => program.missing.length === 0)
  const sure = complete.some((program) => program.signIn === 'confirmed' || program.signIn === 'none')
  if (sure) return runner.problems.length > 0 ? 'readyWithNotes' : 'ready'
  if (complete.some((program) => program.signIn === 'unknown')) return 'readyWithNotes'
  return complete.length > 0 ? 'checking' : 'notReady'
}
