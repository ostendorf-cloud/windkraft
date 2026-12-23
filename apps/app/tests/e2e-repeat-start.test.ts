// SPDX-License-Identifier: Elastic-2.0

import { spawn } from 'node:child_process'
import { mkdtemp, rm } from 'node:fs/promises'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { delimiter, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { stripVTControlCharacters } from 'node:util'
import { describe, expect, it } from 'vitest'
import { portWasTaken } from '../e2e/repeat-start'

const wrapper = fileURLToPath(new URL('../e2e/repeat-start.ts', import.meta.url))
const config = fileURLToPath(new URL('./fixtures/repeat-start/playwright.config.ts', import.meta.url))
const bin = fileURLToPath(new URL('../node_modules/.bin', import.meta.url))
const repeat = /A port was taken before its server used it\. .*\(attempt (\d) of 3\)/g

interface Run {
  code: number | null
  stdout: string
  stderr: string
  repeats: string[]
}

function run(
  args: string[],
  env: Record<string, string>,
  onStdout?: (kill: () => void) => void,
): Promise<Run> {
  const childEnv: NodeJS.ProcessEnv = {
    ...process.env,
    PATH: `${bin}${delimiter}${process.env.PATH}`,
    ...env,
  }
  // The fixture picks its own port unless a case sets one.
  if (!env.E2E_REPEAT_PORT) delete childEnv.E2E_REPEAT_PORT
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, args, { env: childEnv })
    let stdout = ''
    let stderr = ''
    child.stdout.on('data', (chunk: Buffer) => {
      stdout += chunk.toString()
      onStdout?.(() => child.kill('SIGTERM'))
    })
    child.stderr.on('data', (chunk: Buffer) => (stderr += chunk.toString()))
    child.on('error', reject)
    child.on('close', (code) => {
      const plain = stripVTControlCharacters(stderr)
      resolve({
        code,
        stdout: stripVTControlCharacters(stdout),
        stderr: plain,
        repeats: [...plain.matchAll(repeat)].map((match) => match[1]!),
      })
    })
  })
}

// Runs the fixture suite with the real Playwright, in a temporary folder of its own.
async function suite(env: Record<string, string>, wrapped = true): Promise<Run> {
  const dir = await mkdtemp(join(tmpdir(), 'windkraft-repeat-start-'))
  const playwright = ['test', '--config', config, '--output', join(dir, 'results')]
  try {
    return await run(
      wrapped
        ? [wrapper, 'playwright', ...playwright]
        : [join(bin, '../@playwright/test/cli.js'), ...playwright],
      { ...env, REPEAT_DIR: dir },
    )
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
}

describe.concurrent('repeat-start', { timeout: 60_000 }, () => {
  it('starts again when the port of a server was taken', async ({ expect }) => {
    const result = await suite({ REPEAT_CASE: 'taken-once' })
    expect(result.stderr).toContain('EADDRINUSE')
    expect(result.repeats).toEqual(['2'])
    expect(result.stdout).toContain('1 passed')
    expect(result.code).toBe(0)
  })

  it('fails without the wrapper when the port of a server was taken', async ({ expect }) => {
    const result = await suite({ REPEAT_CASE: 'taken-once' }, false)
    expect(result.stderr).toContain('EADDRINUSE')
    expect(result.code).not.toBe(0)
  })

  it('gives up after 3 attempts when the port stays taken', async ({ expect }) => {
    const holder = createServer((_request, response) => response.end('ok'))
    await new Promise<void>((resolve) => holder.listen(0, '127.0.0.1', resolve))
    try {
      const address = holder.address()
      const port = typeof address === 'object' && address ? String(address.port) : ''
      const result = await suite({ E2E_REPEAT_PORT: port })
      expect(result.stdout.match(/is already used/g)).toHaveLength(3)
      expect(result.repeats).toEqual(['2', '3'])
      expect(result.code).not.toBe(0)
    } finally {
      holder.close()
    }
  })

  it('does not repeat another failure of a start', async ({ expect }) => {
    const result = await suite({ REPEAT_CASE: 'other-failure' })
    expect(result.stderr).toContain('the server is broken')
    expect(result.repeats).toEqual([])
    expect(result.code).not.toBe(0)
  })

  it('does not repeat a failed test that names a taken port', async ({ expect }) => {
    const result = await suite({ REPEAT_CASE: 'failing-test' })
    expect(result.stdout).toContain('EADDRINUSE')
    expect(result.stdout).toContain('1 failed')
    expect(result.repeats).toEqual([])
    expect(result.code).not.toBe(0)
  })

  it('passes SIGTERM on, waits for the command and does not start it again', async ({ expect }) => {
    // Takes a while to stop, as the stack does, and then fails like a taken port.
    const command = `
      process.on('SIGTERM', () => setTimeout(() => { console.log('cleaned up'); process.exit(1) }, 200))
      console.log('EADDRINUSE')
      setInterval(() => {}, 1000)
    `
    let sent = false
    const result = await run([wrapper, process.execPath, '-e', command], {}, (kill) => {
      if (!sent) kill()
      sent = true
    })
    expect(result.stdout).toContain('cleaned up')
    expect(result.repeats).toEqual([])
    expect(result.code).toBe(1)
  })
})

describe('portWasTaken', () => {
  it.each([
    ['Node', 'Error: listen EADDRINUSE: address already in use 127.0.0.1:41000'],
    ['Go', '{"level":"ERROR","error":"listen tcp 127.0.0.1:41000: bind: address already in use"}'],
    ['Docker', 'Bind for 127.0.0.1:41000 failed: port is already allocated'],
    [
      'Playwright',
      'Error: http://127.0.0.1:41000 is already used, make sure that nothing is running on the port/url',
    ],
    ['color codes', 'listen \u001b[31mEADDR\u001b[39m\u001b[1mINUSE\u001b[22m'],
  ])('knows the message of %s', (_name, output) => {
    expect(portWasTaken(output)).toBe(true)
  })

  it('does not take another message for it', () => {
    expect(portWasTaken('Error: Process from config.webServer was not able to start. Exit code: 1')).toBe(
      false,
    )
  })
})
