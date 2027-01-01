// SPDX-License-Identifier: Elastic-2.0

import { colorModes } from '../app/composables/useAppearance.ts'
import { codesWithDetail } from '../app/utils/system-comment.ts'
import * as contract from '@windkraft/api-client/enums'
import { decisionScopes, decisionStatuses, skipReasons } from '../app/utils/decisions.ts'
import { settingsInventory } from '../app/utils/settings-tabs.ts'
import { setupAgents } from '../app/utils/host-forms.ts'
import { reviewRanges, rowKinds } from '../app/utils/usage-review.ts'
import { usagePresets, tokenSeries, familyKey } from '../app/utils/usage-report.ts'
import { releaseGroups } from '../app/utils/releases.ts'
import { specialTargets } from '../app/utils/workflow-flow.ts'
import { activityPresets, activityViews, endingSeries } from '../app/utils/activity.ts'
import { otherReasons } from '../app/utils/activity-hold-ups.ts'
import { overviewRanges } from '../app/utils/overview.ts'
import { waitReasons } from '../app/utils/overview-tasks.ts'
import { dayPhrases } from '../app/utils/chat.ts'
import { parse } from 'vue/compiler-sfc'

// The rules of `task check:web-i18n`. The runner in check-i18n.ts reads the files.

export type Messages = { [key: string]: string | Messages }

export type FindingKind =
  | 'missing'
  | 'unknown'
  | 'empty'
  | 'placeholders'
  | 'plural'
  | 'unused'
  | 'undefined-key'
  | 'family'
  | 'fixed-text'
  | 'product-name'
  | 'developer-tool'

export interface Finding {
  kind: FindingKind
  where: string
  detail: string
}

/** Flattens a nested message file to dotted keys and their text. */
export function flatten(messages: Messages, prefix = ''): Record<string, string> {
  const result: Record<string, string> = {}
  for (const [name, value] of Object.entries(messages)) {
    const key = prefix ? `${prefix}.${name}` : name
    if (typeof value === 'string') result[key] = value
    else Object.assign(result, flatten(value, key))
  }
  return result
}

/** The named placeholders of a message, sorted: `{count}`, `{time}`. */
export function placeholders(text: string): string[] {
  return [...new Set([...text.matchAll(/\{(\w+)\}/g)].map((match) => match[1] ?? ''))].sort()
}

/** The number of plural forms of a message: forms are separated by `|`. */
export function pluralForms(text: string): number {
  return text.split('|').length
}

export interface Locale {
  name: string
  messages: Record<string, string>
}

/**
 * Every locale needs every key of the source locale and no other key. A text
 * is not empty, and has the same placeholders and the same plural forms as the
 * source.
 */
export function compareLocales(source: Locale, others: Locale[]): Finding[] {
  const findings: Finding[] = []
  for (const locale of [source, ...others]) {
    for (const [key, text] of Object.entries(locale.messages)) {
      if (text.trim() === '') findings.push({ kind: 'empty', where: locale.name, detail: key })
    }
  }
  for (const other of others) {
    for (const [key, sourceText] of Object.entries(source.messages)) {
      const text = other.messages[key]
      if (text === undefined) {
        findings.push({ kind: 'missing', where: other.name, detail: key })
        continue
      }
      const want = placeholders(sourceText).join(', ')
      const have = placeholders(text).join(', ')
      if (want !== have) {
        findings.push({
          kind: 'placeholders',
          where: other.name,
          detail: `${key}: {${have}} instead of {${want}}`,
        })
      }
      if (pluralForms(sourceText) !== pluralForms(text)) {
        findings.push({
          kind: 'plural',
          where: other.name,
          detail: `${key}: ${pluralForms(text)} forms instead of ${pluralForms(sourceText)}`,
        })
      }
    }
    for (const key of Object.keys(other.messages)) {
      if (!(key in source.messages)) findings.push({ kind: 'unknown', where: other.name, detail: key })
    }
  }
  return findings
}

export interface Usage {
  /** Keys written as a plain string literal anywhere in the code. */
  literals: Set<string>
  /** Prefixes of keys built with a template literal, for example `task.state.`. */
  prefixes: Set<string>
}

/**
 * Finds the keys the code refers to. A key counts as used when it appears as a
 * string literal, or when a template literal starts with its prefix, or when
 * the prefix of its family appears as a string literal (`label('task.state', x)`).
 */
export function findUsage(sources: string[], knownKeys: string[], familyPrefixes: string[] = []): Usage {
  const literals = new Set<string>()
  const prefixes = new Set<string>()
  for (const source of sources) {
    for (const key of knownKeys) {
      if (source.includes(`'${key}'`) || source.includes(`"${key}"`) || source.includes(`\`${key}\``)) {
        literals.add(key)
      }
    }
    for (const match of source.matchAll(/`([A-Za-z0-9_.-]*\.)\$\{/g)) {
      prefixes.add(match[1] ?? '')
    }
    for (const family of familyPrefixes) {
      if (source.includes(`'${family}'`) || source.includes(`"${family}"`)) prefixes.add(`${family}.`)
    }
  }
  return { literals, prefixes }
}

export function findUnused(keys: string[], usage: Usage): Finding[] {
  return keys
    .filter(
      (key) => !usage.literals.has(key) && ![...usage.prefixes].some((prefix) => key.startsWith(prefix)),
    )
    .map((key) => ({ kind: 'unused' as const, where: 'en-US', detail: key }))
}

/** The keys a call such as `t('a.b')`, `te('a.b')`, `messageKey('a.b')` or an entry `labelKey: 'a.b'` names. */
export function findCalledKeys(source: string): string[] {
  const keys = new Set<string>()
  const call = /(?:\$t|(?<![\w$.])(?:t|te|tm|rt|messageKey))\(\s*(['"`])([^'"`$\\\n]+)\1/g
  const entry = /\blabelKey:\s*(['"`])([^'"`$\\\n]+)\1/g
  for (const pattern of [call, entry]) {
    for (const match of source.matchAll(pattern)) keys.add(match[2] ?? '')
  }
  return [...keys]
}

/** A key that the code uses and the source locale does not define. */
export function findUndefinedKeys(file: string, source: string, definedKeys: Set<string>): Finding[] {
  return findCalledKeys(source)
    .filter((key) => !definedKeys.has(key))
    .map((key) => ({ kind: 'undefined-key' as const, where: file, detail: key }))
}

export interface Family {
  prefix: string
  values: readonly string[]
  /** Keys of the family that are not a value of the enum. */
  extra?: readonly string[]
  /** The namespace also contains unrelated static messages. */
  mixed?: boolean
  /** Each value has these messages instead of a single string. */
  children?: readonly string[]
}

/** Every value of an enum of the contract has a text, and no text is left over. */
export function checkFamilies(keys: string[], families: Family[]): Finding[] {
  const findings: Finding[] = []
  for (const family of families) {
    const head = `${family.prefix}.`
    if (family.children) {
      for (const value of family.values)
        for (const child of family.children) {
          if (!keys.includes(head + value + '.' + child))
            findings.push({
              kind: 'family',
              where: family.prefix,
              detail: 'no text for ' + value + '.' + child,
            })
        }
      continue
    }
    const children = new Set(
      keys
        .filter((key) => key.startsWith(head) && !key.slice(head.length).includes('.'))
        .map((key) => key.slice(head.length)),
    )
    const allowed = new Set([...family.values, ...(family.extra ?? [])])
    for (const value of family.values) {
      if (!children.has(value))
        findings.push({ kind: 'family', where: family.prefix, detail: `no text for ${value}` })
    }
    for (const child of children) {
      if (!family.mixed && !allowed.has(child)) {
        findings.push({ kind: 'family', where: family.prefix, detail: `${child} is not in the contract` })
      }
    }
  }
  return findings
}

const textAttributes = new Set(['aria-label', 'aria-description', 'title', 'placeholder', 'alt', 'label'])
const hasLetter = /\p{L}/u
// A call of t(), te() or label() with a key or a family is not fixed text. Its literal is removed before the search.
const keyCall = /(?:\$t|(?<![\w$.])(?:t|te|label))\(\s*(['"`])(?:(?!\1).)*\1/gs
// A literal that is compared is a value of the program, not a text: `kind === 'approval'`.
const comparison = /(?:[=!]==?\s*(['"`])(?:(?!\1).)*\1|(['"`])(?:(?!\2).)*\2\s*[=!]==?)/gs
const literal = /(['"`])((?:\\.|(?!\1)[^\\])*)\1/gs

/** String literals with letters in an expression, outside the key of a t() call. */
export function fixedLiterals(expression: string): string[] {
  const rest = expression.replace(keyCall, '').replace(comparison, '')
  return [...rest.matchAll(literal)].map((match) => match[2] ?? '').filter((text) => hasLetter.test(text))
}

interface TemplateNode {
  type: number
  content?: string | { content?: string }
  props?: {
    type: number
    name: string
    arg?: { content?: string }
    exp?: { content?: string }
    value?: { content: string }
  }[]
  children?: TemplateNode[]
  loc: { start: { line: number } }
}

/**
 * Finds visible text in a template that is not a message key: a text node, a
 * static or bound attribute that carries text, and a string literal in an
 * interpolation, also in a ternary.
 */
export function findFixedText(file: string, source: string): Finding[] {
  const { descriptor } = parse(source, { filename: file })
  const root = descriptor.template?.ast as TemplateNode | null | undefined
  if (!root) return []
  const findings: Finding[] = []
  const add = (line: number, detail: string) =>
    findings.push({ kind: 'fixed-text', where: `${file}:${line}`, detail })

  const visit = (node: TemplateNode) => {
    const line = node.loc.start.line
    if (node.type === 2 && typeof node.content === 'string') {
      const text = node.content.trim()
      if (hasLetter.test(text)) add(line, text)
    }
    if (node.type === 5 && node.content && typeof node.content !== 'string') {
      for (const text of fixedLiterals(node.content.content ?? '')) add(line, `{{ '${text}' }}`)
    }
    if (node.type === 1) {
      for (const prop of node.props ?? []) {
        if (
          prop.type === 6 &&
          textAttributes.has(prop.name) &&
          prop.value &&
          hasLetter.test(prop.value.content)
        ) {
          add(line, `${prop.name}="${prop.value.content}"`)
        }
        if (
          prop.type === 7 &&
          prop.name === 'bind' &&
          prop.arg?.content &&
          textAttributes.has(prop.arg.content)
        ) {
          for (const text of fixedLiterals(prop.exp?.content ?? ''))
            add(line, `:${prop.arg.content}="'${text}'"`)
        }
      }
    }
    for (const child of node.children ?? []) visit(child)
  }
  visit(root)
  return findings
}

// Allow technical names and references to the command or system user.
const oldName =
  /(?<![\w./@-])(?<!\b(?:command|user|Befehl|Benutzer) )windkraft(?![\w/@]|\.\w|-(?:runner|host|core)\b|-\*| orchestrator\b)/

export function findOldName(locale: Locale): Finding[] {
  return Object.entries(locale.messages)
    .filter(([, text]) => oldName.test(text))
    .map(([key, detail]) => ({ kind: 'product-name', where: `${locale.name}.${key}`, detail }))
}

export function findDeveloperTools(where: string, text: string): Finding[] {
  const match =
    /\b(?:mise|task\s+(?:up|down|dev|build|check|generate|fmt)|Taskfile|build from source|aus dem Quellcode)\b/i.exec(
      text,
    )
  return match ? [{ kind: 'developer-tool', where, detail: match[0] }] : []
}

// Message families with one text per value of an enum of the contract.
export const families: Family[] = [
  {
    prefix: 'attribution.codes',
    values: [
      'task',
      'merge',
      'step',
      'brief',
      'commands',
      'missing',
      'brief_total',
      'commands_total',
      'section_rules',
      'section_instruction',
      'section_task',
      'section_context',
      'section_history',
      'section_result',
      'section_skills',
      'skills',
      'search',
      'git',
      'checks',
      'files',
      'other',
      'plugin',
      'skill',
      'expected',
      'available',
      'loaded',
      'offered',
      'read',
      'activated',
    ],
  },
  { prefix: 'task.state', values: contract.taskStates },
  { prefix: 'decisions.status', values: decisionStatuses },
  { prefix: 'decisions.scopeName', values: decisionScopes },
  { prefix: 'decisions.skipReason', values: skipReasons },
  { prefix: 'settings.tabs', values: Object.keys(settingsInventory).filter((id) => id !== 'general') },
  { prefix: 'task.stepStatus', values: contract.stepStatuses },
  { prefix: 'task.attention', values: contract.attentionReasons },
  { prefix: 'task.priority', values: contract.priorities },
  { prefix: 'task.priorityLong', values: contract.priorities },
  { prefix: 'overview.waiting', values: waitReasons },
  { prefix: 'overview.waiting.text', values: waitReasons },
  { prefix: 'task.askLevel', values: contract.askLevels },
  { prefix: 'task.suggestionTarget', values: contract.suggestionTargets },
  { prefix: 'task.comment.kind', values: contract.commentKinds },
  { prefix: 'errors.code', values: contract.errorCodes, extra: ['unknown'] },
  { prefix: 'errors.field', values: contract.fieldErrorCodes, extra: ['unknown'] },
  { prefix: 'inbox.reason', values: contract.inboxReasons },
  { prefix: 'inbox.personReason', values: contract.personReasons },
  { prefix: 'inbox.secret.title', values: contract.secretSources },
  { prefix: 'inbox.secret.text', values: contract.secretSources },
  { prefix: 'task.level', values: contract.notificationLevels },
  // The texts of the push notification. The service worker reads them from public/push-texts.json.
  // A caught secret has one more text per source of the secret, each cause of a silent orchestrator
  // one of its own, and so has each thing that happens to a rented server.
  {
    prefix: 'push.reason',
    values: contract.notificationReasons,
    extra: [
      'fallback',
      'secret_github_login',
      'secret_runner_token',
      'secret_variable',
      'secret_pattern',
      'orchestrator_daily_limit',
      'orchestrator_failed_turns',
      'orchestrator_no_call',
      'rental_unsaved_work',
      'rental_unreachable',
      'rental_cleanup_failed',
      'rental_ended',
    ],
  },
  { prefix: 'push.cause', values: contract.runnerNotReadyCauses },
  { prefix: 'runner.notReady.advice', values: contract.runnerNotReadyCauses },
  { prefix: 'runners.cause', values: contract.runnerNotReadyCauses },
  { prefix: 'run.state', values: contract.runStates },
  { prefix: 'run.failure', values: contract.runFailures },
  { prefix: 'human.kind', values: contract.humanKinds },
  { prefix: 'workflows.checkAction', values: contract.checkActions },
  { prefix: 'project.branch.state', values: contract.defaultBranchStates },
  { prefix: 'workflows.stepType', values: contract.stepTypes },
  { prefix: 'provider.family', values: contract.providerFamilies },
  { prefix: 'provider.billing', values: contract.providerBillings },
  { prefix: 'provider.blocked', values: contract.providerBlocks },
  { prefix: 'task.cancelReason', values: contract.cancelReasons },
  { prefix: 'activity.results.returnReason', values: contract.returnReasons },
  { prefix: 'activity.results.failureReason', values: contract.failureReasons },
  { prefix: 'orchestrator.mode', values: contract.orchestratorModes },
  { prefix: 'orchestrator.key', values: contract.orchestratorKeys },
  { prefix: 'orchestrator.authority', values: contract.orchestratorAuthorityModes },
  { prefix: 'orchestrator.state', values: contract.orchestratorEntryStates },
  { prefix: 'orchestrator.actionState', values: contract.orchestratorActionStates },
  { prefix: 'orchestrator.noWayBack', values: contract.takeBackReasons },
  { prefix: 'source.kind', values: contract.sourceKinds },
  { prefix: 'incoming.state', values: contract.incomingStates },
  { prefix: 'host.operation.state', values: contract.hostOperationStates },
  { prefix: 'host.operation.kind', values: contract.hostOperationKinds },
  { prefix: 'host.step.state', values: contract.hostStepStates },
  { prefix: 'activity.behind.metric', values: contract.statisticsMetrics },
  {
    prefix: 'activity.behind.reason',
    values: [
      ...contract.cancelReasons,
      'open',
      'not_recorded',
      'another_round',
      'done',
      'first_pass',
      'rejected',
      'after_failure',
    ],
  },
  { prefix: 'activity.kind', values: contract.taskActivityKinds },
  { prefix: 'activity.live.by', values: contract.runGroupings },
  { prefix: 'activity.reading', values: contract.activityFindingKeys, extra: ['quota', 'title', 'text'] },
  { prefix: 'activity.results.by', values: contract.statisticsGroupings },
  { prefix: 'chat.notes.stage', values: contract.orchestratorTurnStages },
  { prefix: 'chat.notes.state', values: contract.orchestratorTurnStates },
  { prefix: 'chat.question.effect', values: contract.questionEffectStates },
  { prefix: 'chat.question.state', values: contract.orchestratorQuestionStates },
  { prefix: 'opinions.kind', values: contract.strongRunKinds },
  { prefix: 'opinions.leftOut', values: contract.opinionLeftOutReasons },
  { prefix: 'opinions.reaction', values: contract.opinionReactionKinds },
  { prefix: 'opinions.run', values: contract.opinionRunStates },
  { prefix: 'opinions.stage', values: contract.opinionStages },
  { prefix: 'opinions.state', values: contract.opinionRoundStates },
  {
    prefix: 'orchestrator.notReacting',
    values: contract.orchestratorNotReactingCauses,
    extra: ['title', 'limitTitle', 'link'],
  },
  { prefix: 'providers.limit.unavailable', values: contract.providerLimitUnavailableReasons },
  { prefix: 'providers.name', values: contract.agentTypes },
  { prefix: 'providers.vendor', values: contract.agentTypes },
  { prefix: 'signIn.agent', values: contract.agentTypes },
  { prefix: 'usage.agent', values: contract.agentTypes },
  { prefix: 'usage.family', values: contract.providerFamilies.map(familyKey) },
  { prefix: 'releases.tagCheck.failed', values: contract.releaseTagCheckFailures },
  { prefix: 'releases.tagCheck.skipped', values: contract.releaseTagSkipReasons },
  { prefix: 'runChoice.thinking', values: contract.thinkingLevels, extra: ['label', 'default', 'line'] },
  { prefix: 'runner.metrics.range', values: contract.runnerMetricsRanges },
  { prefix: 'runners.platform', values: contract.runnerPlatforms },
  { prefix: 'settings.notifications.webhook', values: contract.webhookDeliveryStatuses, mixed: true },
  { prefix: 'settings.runnerLogin.field', values: contract.runnerLoginFields },
  { prefix: 'settings.runnerLogin.keySource', values: [...contract.hostKeySources, 'keep'] },
  { prefix: 'settings.tokens.hints', values: contract.apiTokenAccessModes },
  { prefix: 'settings.tokens.kinds', values: contract.apiTokenAccessModes },
  { prefix: 'usage.sessions', values: contract.usageSessions, extra: ['label'] },
  { prefix: 'usageReview.kind', values: contract.usageReviewProposalKinds },
  { prefix: 'usageReview.state', values: contract.usageReviewStates },
  { prefix: 'workflow.agent.schema', values: contract.resultSchemas },
  {
    prefix: 'workflow.compare',
    values: contract.workflowDiffLineKinds.filter((kind) => kind !== 'same'),
    extra: ['unchanged', 'button', 'equal', 'title', 'step', 'order', 'hint'],
  },
  {
    prefix: 'signIn.end',
    values: contract.signInProgressStates.filter(
      (state) => !['starting', 'waiting', 'succeeded'].includes(state),
    ),
    extra: ['noPrompt', 'disconnected'],
  },
  {
    prefix: 'runner.box',
    values: contract.runnerBoundaryStates.filter((state) => state !== 'active'),
    children: ['title', 'text'],
  },
  { prefix: 'incoming.empty', values: contract.incomingStates, children: ['title', 'text'] },
  { prefix: 'settings.suggestions.target', values: contract.suggestionTargets, children: ['label', 'hint'] },
  { prefix: 'host.setup.agent', values: setupAgents },
  {
    prefix: 'host.runner.missing',
    values: [
      ...contract.providerBlocks,
      'disabled',
      'disconnected',
      'noSlots',
      'noAccount',
      'signedOut',
      'signInKind',
      'outsideHours',
    ],
  },
  {
    prefix: 'activity.orchestrator.turns',
    values: [
      ...contract.orchestratorTurnStages,
      'external',
      'turns',
      'input',
      'output',
      'cacheRead',
      'cacheWrite',
      'cost',
    ],
    extra: ['title', 'text', 'caption', 'kind'],
  },
  {
    prefix: 'usageReview',
    values: contract.usageReviewStates.filter((state) => state !== 'done' && state !== 'failed'),
    mixed: true,
  },

  // UI choices, including the series and ranges offered by each chart.
  {
    prefix: 'activity',
    values: ['cpu', 'memory', 'quota'],
    children: ['title', 'text', 'empty', 'chartLabel', 'hidden'],
  },
  { prefix: 'activity.range', values: activityPresets },
  { prefix: 'activity.view', values: activityViews },
  { prefix: 'activity.endings', values: endingSeries.map((series) => series.key), mixed: true },
  { prefix: 'activity.reason', values: otherReasons.map((reason) => reason || 'none') },
  { prefix: 'activity.days', values: ['opened', 'done', 'canceled'], mixed: true },
  {
    prefix: 'activity.orchestrator.answers',
    values: ['median', 'slowestTenth', 'count', 'total', 'proposals', 'questions', 'passed_on'],
    mixed: true,
  },
  {
    prefix: 'activity.orchestrator.decisions',
    values: ['alone', 'accepted', 'passed_on', 'declined', 'taken_back'],
    mixed: true,
  },
  {
    prefix: 'activity.results.findings',
    values: ['done', 'duplicate', 'filed', 'notRecorded', 'notWanted', 'open', 'rejected'],
    mixed: true,
  },
  { prefix: 'activity.runnerReason', values: ['no_runner', 'runner_not_ready', 'runner_refused'] },
  { prefix: 'activity.today', values: ['open', 'closed', 'running', 'waiting'], mixed: true },
  { prefix: 'activity.waits', values: ['median', 'slow', 'count', 'open'], mixed: true },
  { prefix: 'activity.waits.row', values: ['runner', 'person', 'orchestrator', 'startToDone'] },
  { prefix: 'chat.day', values: dayPhrases, extra: ['log'] },
  { prefix: 'chat.question.outcome', values: ['approve', 'reject'] },
  { prefix: 'chat.view', values: ['messages', 'notes'] },
  {
    prefix: 'chat.state',
    values: [
      'off',
      'sessionWorking',
      'sessionWaiting',
      'sessionNone',
      'limit',
      'working',
      'failed',
      'waiting',
      'closed',
    ],
    mixed: true,
  },
  {
    prefix: 'decisions.empty',
    values: ['none', 'noIndex', 'noRecords', 'filtered'],
    children: ['title', 'text'],
  },
  { prefix: 'host.runner.verdict', values: ['checking', 'notReady', 'ready', 'readyWithNotes'] },
  {
    prefix: 'orchestrator.settings.models',
    values: ['decide_run', 'sort_run', 'decide_runHint', 'sort_runHint'],
    mixed: true,
  },
  {
    prefix: 'orchestrator.settings.rules.import.refused',
    values: ['conflict', 'line', 'notLoaded', 'nothingNew', 'server', 'tooBig', 'tooMany'],
  },
  {
    prefix: 'orchestrator.settings.rules.import.state',
    values: ['ambiguousProject', 'exists', 'notHeading', 'tooLong', 'unknownProject'],
  },
  { prefix: 'orchestrator.value', values: ['true', 'false', 'noGroup'] },
  { prefix: 'overview.range', values: overviewRanges },
  { prefix: 'providers.limit', values: ['five_hour', 'week', 'model'], mixed: true },
  { prefix: 'providers.pace', values: ['fiveHour', 'lasts', 'tooEarly', 'usedUp', 'week'] },
  { prefix: 'providers.tokens', values: ['k', 'm'] },
  { prefix: 'push.hint', values: ['denied', 'device', 'failed', 'install', 'unconfigured', 'unsupported'] },
  { prefix: 'releases.group', values: releaseGroups },
  { prefix: 'releases.tagCheck.difference', values: ['noTag', 'notContained', 'otherTag'] },
  { prefix: 'runner.hours', values: ['from', 'to'], mixed: true },
  {
    prefix: 'runners.message',
    values: [
      'versionMismatch',
      'programUnavailable',
      'notSignedIn',
      'pluginMissing',
      'pluginVersion',
      'gitMissing',
      'ghMissing',
      'ghLogin',
      'gitSign',
      'problem',
      'hint',
    ],
    extra: ['count'],
  },
  { prefix: 'runners.outside', values: ['again', 'checksLeft', 'done', 'runsLeft'] },
  { prefix: 'runners.pause', values: ['checksLeft', 'done', 'runsLeft'] },
  {
    prefix: 'runners.state',
    values: ['connected', 'disconnected', 'notReady', 'outsideHours', 'paused', 'pausing'],
  },
  {
    prefix: 'session.context',
    values: ['plugins', 'skills', 'pluginsUnknown', 'skillsUnknown', 'pluginCount', 'skillCount'],
    mixed: true,
  },
  { prefix: 'settings.budgets.problem', values: ['account', 'daily', 'duplicate', 'monthly', 'none'] },
  { prefix: 'settings.notifications.webhook.problem', values: ['https', 'long', 'refused', 'required'] },
  { prefix: 'settings.runnerLogin.hostsUnknown', values: ['failed', 'loading'] },
  { prefix: 'settings.tokens.expiry', values: ['unlimited', '30', '90', '365'] },
  { prefix: 'task.usage', values: ['pluginsLine', 'skillsLine'], mixed: true },
  { prefix: 'task.waitingReason', values: ['other', 'otherOn', 'slot', 'slotOn', 'slotWithUnpushedWork'] },
  { prefix: 'terminal.error', values: ['network', 'recording_expired', 'refused', 'run_not_found'] },
  { prefix: 'terminal.status', values: ['empty', 'error', 'finished', 'live', 'loading', 'reconnecting'] },
  { prefix: 'theme', values: colorModes },
  { prefix: 'usage.limits', values: ['notListed', 'noneInRange'], mixed: true },
  {
    prefix: 'usage.limits',
    values: ['fiveHour', 'week'],
    children: ['title', 'text', 'caption', 'chartLabel'],
  },
  { prefix: 'usage.limits.forecast', values: ['lasts', 'none', 'runsOut', 'tooEarly', 'usedUp'] },
  { prefix: 'usage.range', values: usagePresets },
  { prefix: 'usage.summary.change', values: ['less', 'more', 'same'] },
  { prefix: 'usage.tokens', values: tokenSeries.map((series) => series.key), mixed: true },
  { prefix: 'usageReview.range', values: reviewRanges },
  {
    prefix: 'usageReview.row',
    values: [
      ...rowKinds,
      'pluginSet',
      'pluginsNone',
      'pluginsUnknown',
      'skillsNone',
      'skillsUnknown',
      'other',
    ],
  },
  {
    prefix: 'usageReview.number',
    values: [
      'tokens',
      'share',
      'cost',
      'runs',
      'tasks',
      'tokensPerTask',
      'rounds',
      'merged',
      'tokensPerMerge',
      'count',
      'passedOnRepeat',
      'done',
      'backlog',
      'duplicate',
      'notWanted',
      'notRecorded',
      'mergedWithLines',
      'linesAdded',
      'linesRemoved',
      'tokensOfMerged',
      'tokensPerLine',
      'tokensPerRun',
      'briefRuns',
      'averageBrief',
      'largestBrief',
    ],
  },
  { prefix: 'workflow.target', values: specialTargets },
  // System codes outside the known detail list fall back to the server body.
  { prefix: 'task.systemComment', values: codesWithDetail, mixed: true },
  {
    prefix: 'orchestrator.field',
    values: [
      'title',
      'description',
      'priority',
      'blocked_by',
      'limits',
      'project_id',
      'state',
      'target_release',
      'body',
      'outcome',
      'comment',
      'reason',
      'step_key',
      'step',
      'runner_id',
      'answer',
      'monthly_usd',
      'daily_usd',
      'timeout_seconds',
      'account',
      'other',
      'until_task_id',
      'level',
      'model',
      'max_runs',
      'workflow_id',
      'priority_group_id',
      'removed_person_steps',
      'added_merge_steps',
      'enabled',
      'slots',
    ],
  },
]

const registered = new Set(families.map((family) => family.prefix))
const openFamilies = new Set([
  'host.step', // Host step keys are free text, with optional operation-specific overrides.
])

export function findUnknownFamilies(file: string, source: string): Finding[] {
  const prefixes = new Set<string>()
  const translation = /\b(?:t|te|tm|rt|messageKey|hasMessage)\s*\(\s*(?:[^()\n]*[?:]\s*)?$/
  const argumentsUsed = new Set(
    [...source.matchAll(/\b(?:t|te|tm|rt|messageKey|hasMessage)\s*\(\s*(\w+)/g)].map((match) => match[1]),
  )
  // The error and reason helpers return a key to callers in other files.
  for (const builder of source.matchAll(
    /\bfunction\s+(?:\w*MessageKey|reasonKey)\b[^{}]*\{([\s\S]*?)\n\}/gi,
  )) {
    for (const key of builder[1]!.matchAll(/`([\w.-]+)\.\$\{/g)) prefixes.add(key[1]!)
  }
  for (const match of source.matchAll(/`([\w.-]+)\.\$\{/g)) {
    const before = source.slice(0, match.index)
    const binding = /(?:const|let)\s+(\w+)(?:\s*:\s*string)?\s*=\s*$/.exec(before)
    if (
      translation.test(before) ||
      /\blabelKey:\s*$|:error="[^"]*\?\s*$/.test(before) ||
      (binding && argumentsUsed.has(binding[1]))
    ) {
      prefixes.add(match[1]!)
    }
  }
  for (const loop of source.matchAll(/\bfor\s*\(const\s+(\w+)\s+of\s+\[([^\]]+)\]/g)) {
    if (argumentsUsed.has(loop[1])) {
      for (const key of loop[2]!.matchAll(/`([\w.-]+)\.\$\{/g)) prefixes.add(key[1]!)
    }
  }
  const helpers = new Set(['label', 'enumLabel'])
  for (const match of source.matchAll(/\b(\w+)\s*=\s*useEnumLabel\(\)/g)) helpers.add(match[1]!)
  // Mapped arguments can come from another file. Check every member of the helper's input type.
  const union = /\btype\s+LabelFamily\s*=((?:\s*\|?\s*['"][\w.-]+['"])+)/.exec(source)
  for (const member of union?.[1]?.matchAll(/['"]([\w.-]+)['"]/g) ?? []) prefixes.add(member[1]!)
  const bindings = new Map<string, string>()
  for (const match of source.matchAll(/\bconst\s+(\w+)(?:\s*:\s*LabelFamily)?\s*=\s*(['"`])([\w.-]+)\2/g)) {
    bindings.set(match[1]!, match[3]!)
  }
  for (const match of source.matchAll(/\b(\w+)\s*\(\s*(?:(['"`])([\w.-]+)\2|(\w+))\s*,/g)) {
    if (!helpers.has(match[1]!)) continue
    const family = match[3] ?? bindings.get(match[4]!)
    if (family) prefixes.add(family)
  }
  return [...prefixes]
    .filter((prefix) => !registered.has(prefix) && !openFamilies.has(prefix))
    .map((prefix) => ({ kind: 'family', where: file, detail: 'unregistered prefix ' + prefix }))
}
