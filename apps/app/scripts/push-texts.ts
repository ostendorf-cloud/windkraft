// SPDX-License-Identifier: Elastic-2.0

// Writes `public/push-texts.json`, the texts of the push notification in every language, from the
// message files of the app (`push.reason.*`). The service worker cannot use the bundle of the app, so it
// reads this file. `--check` writes nothing and fails when the file is stale.
import { readdir, readFile, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { flatten, type Messages } from './i18n-check-lib.ts'

const root = fileURLToPath(new URL('..', import.meta.url))
const target = join(root, 'public', 'push-texts.json')
const prefix = 'push.reason.'

const texts: Record<string, { reasons: Record<string, string> }> = {}
const dir = join(root, 'i18n', 'locales')
for (const file of (await readdir(dir)).filter((name) => name.endsWith('.json')).sort()) {
  const flat = flatten(JSON.parse(await readFile(join(dir, file), 'utf8')) as Messages)
  const reasons: Record<string, string> = {}
  for (const [key, text] of Object.entries(flat)) {
    if (key.startsWith(prefix)) reasons[key.slice(prefix.length)] = text
  }
  texts[file.replace(/\.json$/, '')] = { reasons }
}
const output = `${JSON.stringify(texts, null, 2)}\n`

if (process.argv.includes('--check')) {
  let current: string
  try {
    current = await readFile(target, 'utf8')
  } catch {
    current = ''
  }
  if (current !== output) {
    console.error('public/push-texts.json is stale. Run `task generate:web-push`.')
    process.exit(1)
  }
  console.log('The push texts are current.')
} else {
  await writeFile(target, output)
  console.log(`Wrote ${target}`)
}
