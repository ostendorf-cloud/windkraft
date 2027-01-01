// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { LiveRun } from './overview'
import { runnerOutdated, signInEnd } from './sign-in'

// What a card of the Runners page shows, without the view.

type Runner = Schemas['Runner']
type AgentType = Schemas['AgentType']
type Capacity = Schemas['RunnerCapacityState']

/** An agent type with no login of its own shows no sign-in: there is nothing to sign in to. */
export function hasLogin(agentType: AgentType): boolean {
  return agentType !== 'opencode'
}

/**
 * What a runner that takes no new work still does: the key of its badge and of its sentence, and the
 * count in it. `until` is set for a runner outside its hours: when it takes work again.
 */
export interface PauseView {
  badge: 'pausing' | 'paused' | 'outsideHours'
  text: 'runsLeft' | 'checksLeft' | 'done'
  count: number
  until: string | null
}

/**
 * `null` for a runner that takes work. A pause by a person comes before the hours. The server counts
 * the work, so it also covers checks.
 */
export function pauseView(
  runner: Pick<Runner, 'enabled' | 'live_runs' | 'live_checks' | 'outside_hours_until'>,
): PauseView | null {
  const until = runner.enabled ? runner.outside_hours_until : null
  if (runner.enabled && !until) return null
  const view = (text: PauseView['text'], count: number): PauseView => ({
    badge: until ? 'outsideHours' : count > 0 ? 'pausing' : 'paused',
    text,
    count,
    until,
  })
  if (runner.live_runs > 0) return view('runsLeft', runner.live_runs)
  if (runner.live_checks > 0) return view('checksLeft', runner.live_checks)
  return view('done', 0)
}

/** The projects the runner gets no run of at `now`: a list that was read earlier may hold ended ones. */
export function heldOffProjects(
  runner: Pick<Runner, 'refused_projects'>,
  now: number = Date.now(),
): Schemas['RunnerProjectRefusal'][] {
  return (runner.refused_projects ?? []).filter((entry) => new Date(entry.until).getTime() > now)
}

/** One row of a card: an agent program with one of its accounts. */
export interface ProgramRow {
  /** Unique in a card, also when a program has several accounts. */
  key: string
  /** Names the row in the page: the agent type, with the account when the program has several. */
  id: string
  /** Whether the program has several accounts on the runner. */
  several: boolean
  /** The command that signs this account in on the host, as the server names it. */
  command: string | null
  agentType: AgentType
  account: string | null
  slots: number
  /** The live runs of the row, or `null` while the runs are not known. */
  used: number | null
  /** The part of the slots in use, 0 to 100. `null` while the runs are not known. */
  percent: number | null
  signIn: Capacity['sign_in']
}

/**
 * The rows of the programs of a runner. `liveRuns` are the live runs of this runner, or `null` when they
 * are not known. A program without slots shows only when it is signed in or still has a live run.
 */
export function programRows(
  runner: Pick<Runner, 'capacity'>,
  liveRuns: Pick<LiveRun, 'agentType' | 'account'>[] | null,
): ProgramRow[] {
  return runner.capacity.flatMap((item) => {
    // A program with several accounts counts the runs of each account on its own row.
    const several = runner.capacity.filter((other) => other.agent_type === item.agent_type).length > 1
    const used =
      liveRuns?.filter(
        (run) => run.agentType === item.agent_type && (!several || run.account === item.account),
      ).length ?? null
    if (item.slots === 0 && !used && item.sign_in.state !== 'signed_in') return []
    const full = item.slots > 0 ? item.slots : 1
    return [
      {
        key: `${item.agent_type}:${item.account ?? ''}`,
        id: several ? `${item.agent_type}-${item.account}` : item.agent_type,
        several,
        command: item.sign_in_command,
        agentType: item.agent_type,
        account: item.account,
        slots: item.slots,
        used,
        percent: used === null ? null : Math.min(100, (used / full) * 100),
        signIn: item.sign_in,
      },
    ]
  })
}

/** The slots of the programs of one or more runners. `used` is `null` while the live runs are not known. */
export function slotTotals(rows: readonly Pick<ProgramRow, 'slots' | 'used'>[]): {
  used: number | null
  slots: number
} {
  return {
    used: rows.some((row) => row.used === null) ? null : rows.reduce((sum, row) => sum + row.used!, 0),
    slots: rows.reduce((sum, row) => sum + row.slots, 0),
  }
}

/** Whether there is something to do about the sign-in of a program: signed out, unknown, or ending soon. */
export function needsSignIn(
  item: { agentType: AgentType; signIn: Capacity['sign_in'] },
  now: number = Date.now(),
): boolean {
  const { agentType, signIn } = item
  if (!hasLogin(agentType) || signIn.checking || runnerOutdated(signIn)) return false
  if (signIn.state !== 'signed_in') return true
  return signInEnd(signIn, now)?.warn ?? false
}

export type RunnerMessageKey =
  | 'versionMismatch'
  | 'programUnavailable'
  | 'notSignedIn'
  | 'pluginMissing'
  | 'pluginVersion'
  | 'gitMissing'
  | 'ghMissing'
  | 'ghLogin'
  | 'gitSign'
  | 'problem'
  | 'hint'

export interface RunnerMessage {
  level: 'problem' | 'hint'
  /** The key of the short line, or `null` when the message shows only in the details. */
  key: RunnerMessageKey | null
  params: Record<string, string>
  /** The text as the runner sent it. */
  text: string
}

const warningPrefix = 'warning: '

/** The texts the runner sends that have a short line of their own. */
const knownTexts: [RegExp, RunnerMessageKey, string[]][] = [
  [
    /^(\S+) is version (\S+), windkraft was verified with (\S+)$/,
    'versionMismatch',
    ['program', 'version', 'verified'],
  ],
  [/^agent program "([^"]+)" not found\b/, 'programUnavailable', ['program']],
  [/^the agent program (.+?) does not run\b/, 'programUnavailable', ['program']],
  [/^the agent (\S+) reports that it is not signed in\b/, 'notSignedIn', ['program']],
  [/^the required plugin (\S+) is not loaded$/, 'pluginMissing', ['plugin']],
  [/^the required plugin (\S+) needs version ([^,]+), loaded: /, 'pluginVersion', ['plugin', 'version']],
  [/^git is not installed\b/, 'gitMissing', []],
  [/^gh is not installed\b/, 'ghMissing', []],
  [/^gh is not logged in\b/, 'ghLogin', []],
  [/^git cannot sign a commit\b/, 'gitSign', []],
]

/** The `problems` of a runner as messages. A text the app does not know gets a general line. */
export function runnerMessages(runner: Pick<Runner, 'problems' | 'capacity'>): RunnerMessage[] {
  return runner.problems.map((text) => {
    const level = text.startsWith(warningPrefix) ? 'hint' : 'problem'
    const body = level === 'hint' ? text.slice(warningPrefix.length) : text
    for (const [pattern, key, names] of knownTexts) {
      const found = pattern.exec(body)
      if (!found) continue
      const params = Object.fromEntries(names.map((name, i) => [name, found[i + 1]!]))
      // The runner names a program by its path: the file name says enough.
      if (params.program) params.program = params.program.split(/[/\\]/).at(-1)!
      // An older runner keeps this text after the sign-in, until it connects again.
      const items = runner.capacity.filter((item) => item.agent_type === params.program)
      const stale =
        key === 'notSignedIn' && items.length > 0 && items.every((item) => item.sign_in.state === 'signed_in')
      return { level, key: stale ? null : key, params, text }
    }
    return { level, key: level === 'hint' ? 'hint' : 'problem', params: {}, text }
  })
}

export interface ProblemLine {
  level: RunnerMessage['level']
  key: RunnerMessageKey
  params: Record<string, string>
  count: number
}

/** The short lines of the messages: equal lines show once with their number, problems first. */
export function messageLines(messages: RunnerMessage[]): ProblemLine[] {
  const lines = new Map<string, ProblemLine>()
  for (const { level, key, params } of messages) {
    if (key === null) continue
    const id = JSON.stringify([level, key, params])
    const line = lines.get(id)
    if (line) line.count++
    else lines.set(id, { level, key, params, count: 1 })
  }
  return [...lines.values()].sort((a, b) => Number(a.level === 'hint') - Number(b.level === 'hint'))
}
