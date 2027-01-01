// SPDX-License-Identifier: Elastic-2.0

// `task check:web-i18n`: the message files agree with each other, with the code and with the contract.
import { fileURLToPath } from 'node:url'
import { families, findUnknownFamilies } from './i18n-check-lib.ts'
import { runI18nCheck } from './i18n-check-runner.ts'

export function checkApp(root: string) {
  return runI18nCheck(root, {
    families,
    // The service worker uses these through the generated push-texts.json.
    generatedPrefixes: ['push.reason.', 'push.cause.', 'push.message.'],
    checkSource: findUnknownFamilies,
  })
}

if (import.meta.main) process.exitCode = await checkApp(fileURLToPath(new URL('..', import.meta.url)))
