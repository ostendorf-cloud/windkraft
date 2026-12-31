// SPDX-License-Identifier: Elastic-2.0

import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, it, vi } from 'vitest'
import { checkLanding } from '../scripts/check-i18n'

it('checks locale text and installation snippets for contributor instructions', async ({
  onTestFinished,
}) => {
  const root = await mkdtemp(join(tmpdir(), 'landing-'))
  onTestFinished(() => rm(root, { recursive: true, force: true }))
  const dir = join(root, 'i18n', 'locales')
  await mkdir(dir, { recursive: true })
  await mkdir(join(root, 'app'))
  await writeFile(join(root, 'app', 'page.ts'), "t('install')")
  const source = join(dir, 'en-US.json')
  await writeFile(source, '{"install":"Install Windkraft"}')
  using errors = vi.spyOn(console, 'error').mockImplementation(() => {})
  using output = vi.spyOn(console, 'log').mockImplementation(() => {})
  expect(await checkLanding(root)).toBe(0)
  expect(output).toHaveBeenCalledWith('i18n is consistent: 1 keys in 1 locales.')
  await writeFile(source, '{"install":"Run mise"}')
  expect(await checkLanding(root, [{ file: 'install.sh', code: 'task up' }])).toBe(1)
  expect(errors).toHaveBeenCalledWith('Contributor instruction: en-US.install: mise')
  expect(errors).toHaveBeenCalledWith('Contributor instruction: install.sh: task up')
  expect(errors).toHaveBeenCalledWith('2 finding(s).')
})
