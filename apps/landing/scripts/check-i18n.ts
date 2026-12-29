// SPDX-License-Identifier: Elastic-2.0

// `task check:landing-i18n`: both message files have the same keys and placeholders, every key is
// used, every key the code names exists and no template holds fixed text. The rules are those of
// the web app: this file reads the files of the landing page and runs them.
import { readdir, readFile } from 'node:fs/promises'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import {
  compareLocales,
  findOldName,
  findDeveloperTools,
  findFixedText,
  findUndefinedKeys,
  findUnused,
  findUsage,
  flatten,
  type Finding,
  type FindingKind,
  type Locale,
  type Messages,
} from '../../app/scripts/i18n-check-lib.ts'
import { helmSecrets, installCommands, runnerToken, valuesFiles } from '../shared/install.ts'

const root = fileURLToPath(new URL('..', import.meta.url))
const sourceLocale = 'en-US'
const localeDir = join(root, 'i18n', 'locales')

async function walk(dir: string): Promise<string[]> {
  const files: string[] = []
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name)
    if (entry.isDirectory()) files.push(...(await walk(path)))
    else files.push(path)
  }
  return files
}

const locales: Locale[] = []
for (const file of (await readdir(localeDir)).filter((name) => name.endsWith('.json')).sort()) {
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

const findings: Finding[] = [
  ...locales.flatMap(findOldName),
  ...compareLocales(
    source,
    locales.filter((locale) => locale !== source),
  ),
  ...findUnused(sourceKeys, findUsage(sources, sourceKeys)),
]
for (const { name, messages } of locales) {
  for (const [key, text] of Object.entries(messages)) {
    findings.push(...findDeveloperTools(name + '.' + key, text))
  }
}
for (const [way, text] of Object.entries(installCommands)) {
  findings.push(...findDeveloperTools(way, text))
}
for (const snippet of [helmSecrets, runnerToken, ...Object.values(valuesFiles)]) {
  findings.push(...findDeveloperTools(snippet.file, snippet.code))
}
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
