// SPDX-License-Identifier: Elastic-2.0

// `task check:web-i18n`: the message files agree with each other, with the code and with the contract.
import { readdir, readFile } from 'node:fs/promises'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import {
  checkFamilies,
  compareLocales,
  findOldName,
  findFixedText,
  findUndefinedKeys,
  findUnused,
  findUsage,
  flatten,
  families,
  findUnknownFamilies,
  type Finding,
  type FindingKind,
  type Locale,
  type Messages,
} from './i18n-check-lib.ts'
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
  ...locales.flatMap((locale) =>
    checkFamilies(Object.keys(locale.messages), families).map((finding) => ({
      ...finding,
      where: locale.name + '.' + finding.where,
    })),
  ),
]
const defined = new Set(sourceKeys)
codeFiles.forEach((file, index) => {
  const text = sources[index] ?? ''
  const name = relative(root, file)
  findings.push(...findUnknownFamilies(name, text))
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
