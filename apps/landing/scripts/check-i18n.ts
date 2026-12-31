// SPDX-License-Identifier: Elastic-2.0

import { fileURLToPath } from 'node:url'
import { findDeveloperTools, type Finding, type Locale } from '../../app/scripts/i18n-check-lib.ts'
import { runI18nCheck } from '../../app/scripts/i18n-check-runner.ts'
import { helmSecrets, installCommands, runnerToken, valuesFiles } from '../shared/install.ts'

const installation = [
  ...Object.entries(installCommands).map(([file, code]) => ({ file, code })),
  helmSecrets,
  runnerToken,
  ...Object.values(valuesFiles),
]

export function checkLanding(root: string, snippets: { file: string; code: string }[] = installation) {
  function extra(locales: Locale[]): Finding[] {
    const findings: Finding[] = []
    for (const { name, messages } of locales) {
      for (const [key, text] of Object.entries(messages)) {
        findings.push(...findDeveloperTools(name + '.' + key, text))
      }
    }

    for (const snippet of snippets) findings.push(...findDeveloperTools(snippet.file, snippet.code))
    return findings
  }
  return runI18nCheck(root, { extra })
}

if (import.meta.main) process.exitCode = await checkLanding(fileURLToPath(new URL('..', import.meta.url)))
