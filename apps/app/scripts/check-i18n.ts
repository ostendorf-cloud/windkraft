// SPDX-License-Identifier: Elastic-2.0

// `task check:web-i18n`: the message files agree with each other, with the code and with the contract.
import { readdir, readFile } from 'node:fs/promises'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import * as contract from '@windkraft/api-client/enums'
import {
  checkFamilies,
  compareLocales,
  findOldName,
  findFixedText,
  findUndefinedKeys,
  findUnused,
  findUsage,
  flatten,
  type Family,
  type Finding,
  type FindingKind,
  type Locale,
  type Messages,
} from './i18n-check-lib.ts'
import { decisionScopes, decisionStatuses, skipReasons } from '../app/utils/decisions.ts'
import { settingsInventory } from '../app/utils/settings-tabs.ts'

const root = fileURLToPath(new URL('..', import.meta.url))
const sourceLocale = 'en-US'
const localeDir = join(root, 'i18n', 'locales')

// Message families with one text per value of an enum of the contract.
const families: Family[] = [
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
  // one of its own.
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
]

async function walk(dir: string): Promise<string[]> {
  const files: string[] = []
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name)
    if (entry.isDirectory()) files.push(...(await walk(path)))
    else files.push(path)
  }
  return files
}

const localeFiles = (await readdir(localeDir)).filter((name) => name.endsWith('.json')).sort()
const locales: Locale[] = []
for (const file of localeFiles) {
  const messages = JSON.parse(await readFile(join(localeDir, file), 'utf8')) as Messages
  locales.push({ name: file.replace(/\.json$/, ''), messages: flatten(messages) })
}

const source = locales.find((locale) => locale.name === sourceLocale)
if (!source) {
  console.error(`The source locale ${sourceLocale} is missing in ${relative(root, localeDir)}.`)
  process.exit(1)
}
const sourceKeys = Object.keys(source.messages)

const codeFiles = (await walk(join(root, 'app'))).filter((file) => /\.(vue|ts)$/.test(file))
const sources = await Promise.all(codeFiles.map((file) => readFile(file, 'utf8')))

const usage = findUsage(
  sources,
  sourceKeys,
  families.map((family) => family.prefix),
)
// The service worker uses these through the generated push-texts.json.
usage.prefixes.add('push.reason.')
usage.prefixes.add('push.cause.')
usage.prefixes.add('push.message.')
const findings: Finding[] = [
  ...locales.flatMap(findOldName),
  ...compareLocales(
    source,
    locales.filter((locale) => locale !== source),
  ),
  ...findUnused(sourceKeys, usage),
  ...checkFamilies(sourceKeys, families),
]
const defined = new Set(sourceKeys)
codeFiles.forEach((file, index) => {
  const text = sources[index] ?? ''
  const name = relative(root, file)
  findings.push(...findUndefinedKeys(name, text, defined))
  if (file.endsWith('.vue')) findings.push(...findFixedText(name, text))
})

const titles: Record<FindingKind, string> = {
  missing: 'Missing key',
  unknown: 'Key not in the source locale',
  empty: 'Empty text',
  placeholders: 'Placeholders differ',
  plural: 'Plural forms differ',
  unused: 'Unused key',
  'undefined-key': 'Key used in code but not defined',
  family: 'Value of the contract',
  'product-name': 'Write Windkraft',
  'developer-tool': 'Contributor instruction',
  'fixed-text': 'Fixed text in a template',
}
for (const finding of findings) {
  console.error(`${titles[finding.kind]}: ${finding.where}: ${finding.detail}`)
}
if (findings.length > 0) {
  console.error(`${findings.length} finding(s).`)
  process.exit(1)
}
console.log(`i18n is consistent: ${sourceKeys.length} keys in ${locales.length} locales.`)
