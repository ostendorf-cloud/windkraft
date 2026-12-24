// SPDX-License-Identifier: Elastic-2.0

import { spawn } from 'node:child_process'
import { existsSync } from 'node:fs'
import { mkdtemp, rm } from 'node:fs/promises'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { delimiter, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { stripVTControlCharacters } from 'node:util'
import { describe, expect, it, type TestContext } from 'vitest'
import { portWasTaken } from '../e2e/repeat-start'

const wrapper = fileURLToPath(new URL('../e2e/repeat-start.ts', import.meta.url))
const config = fileURLToPath(new URL('./fixtures/repeat-start/playwright.config.ts', import.meta.url))
const bin = fileURLToPath(new URL('../node_modules/.bin', import.meta.url))
const repeat = /A port was taken before its server used it\. .*\(attempt (\d) of 3\)/g

interface Run {
  code: number | null
  stdout: string
  stderr: string
  // Both streams, in the order they arrived.
  output: string
  repeats: string[]
  // What arrived after the signal of a case.
  afterSignal?: string
  // Set by a suite: the server of the fixture got its SIGTERM.
  cleaned?: boolean
}

function run(
  onTestFailed: TestContext['onTestFailed'],
  args: string[],
  env: Record<string, string>,
  onOutput?: (output: string, kill: (signal: NodeJS.Signals) => void) => void,
): Promise<Run> {
  const childEnv: NodeJS.ProcessEnv = {
    ...process.env,
    PATH: `${bin}${delimiter}${process.env.PATH}`,
    ...env,
  }
  // The fixture makes its own value of the run.
  delete childEnv.E2E_RUN_ID
  // The fixture picks its own port unless a case sets one.
  if (!env.E2E_REPEAT_PORT) delete childEnv.E2E_REPEAT_PORT
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, args, { env: childEnv })
    let stdout = ''
    let stderr = ''
    let output = ''
    let signaled: number | undefined
    let ended = false
    // The assertions alone do not explain a rare failure, so a failed case prints what its run did.
    onTestFailed(({ task }) => {
      const status = ended ? `exit code ${child.exitCode}` : 'still running'
      console.error(`${task.name}: ${status}\n${stripVTControlCharacters(output)}`)
    })
    const seen = (chunk: Buffer) => {
      output += chunk.toString()
      onOutput?.(output, (signal) => {
        signaled ??= output.length
        child.kill(signal)
      })
    }
    child.stdout.on('data', (chunk: Buffer) => {
      stdout += chunk.toString()
      seen(chunk)
    })
    child.stderr.on('data', (chunk: Buffer) => {
      stderr += chunk.toString()
      seen(chunk)
    })
    child.on('error', reject)
    child.on('close', (code) => {
      ended = true
      const plain = stripVTControlCharacters(stderr)
      resolve({
        code,
        stdout: stripVTControlCharacters(stdout),
        stderr: plain,
        output: stripVTControlCharacters(output),
        afterSignal: signaled === undefined ? undefined : stripVTControlCharacters(output.slice(signaled)),
        repeats: [...plain.matchAll(repeat)].map((match) => match[1]!),
      })
    })
  })
}

// Another process of the host can take a port for real during a case, and the wrapper then rightly
// starts again. So a case checks that nothing is repeated after the event it is about.
function repeatedAfter(output: string, event: string): boolean {
  const at = output.indexOf(event)
  if (at < 0) throw new Error(`the output does not have "${event}"`)
  return output.slice(at).match(repeat) !== null
}

// Holds a free port and answers every request on it with the status. With 404, Playwright does not
// take it for a running server and still starts the server of the fixture, and no other process can
// take the port.
async function holdPort(status: number): Promise<{ port: string; close: () => void }> {
  const holder = createServer((_request, response) => response.writeHead(status).end('ok'))
  await new Promise<void>((resolve) => holder.listen(0, '127.0.0.1', resolve))
  const address = holder.address()
  const port = typeof address === 'object' && address ? String(address.port) : ''
  return { port, close: () => holder.close() }
}

// Runs the fixture suite with the real Playwright, in a temporary folder of its own.
async function suite(
  onTestFailed: TestContext['onTestFailed'],
  env: Record<string, string>,
  { wrapped = true, stop }: { wrapped?: boolean; stop?: { at: string; signal: NodeJS.Signals } } = {},
): Promise<Run> {
  const dir = await mkdtemp(join(tmpdir(), 'windkraft-repeat-start-'))
  const playwright = ['test', '--config', config, '--output', join(dir, 'results')]
  let sent = false
  try {
    const result = await run(
      onTestFailed,
      wrapped
        ? [wrapper, 'playwright', ...playwright]
        : [join(bin, '../@playwright/test/cli.js'), ...playwright],
      { ...env, REPEAT_DIR: dir },
      (output, kill) => {
        if (!stop || sent || !output.includes(stop.at)) return
        sent = true
        kill(stop.signal)
      },
    )
    return { ...result, cleaned: existsSync(join(dir, 'cleaned')) }
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
}

describe.concurrent('repeat-start', { timeout: 60_000 }, () => {
  it('starts again when the port of a server was taken', async ({ expect, onTestFailed }) => {
    const result = await suite(onTestFailed, { REPEAT_CASE: 'taken-once' })
    expect(result.stderr).toContain('EADDRINUSE')
    // A further repeat means that the port of the second attempt was taken for real.
    expect(result.repeats[0]).toBe('2')
    expect(result.stdout).toContain('1 passed')
    expect(result.code).toBe(0)
  })

  it('fails without the wrapper when the port of a server was taken', async ({ expect, onTestFailed }) => {
    const result = await suite(onTestFailed, { REPEAT_CASE: 'taken-once' }, { wrapped: false })
    // Either message: another process can hold the port before the server does.
    expect(portWasTaken(result.output)).toBe(true)
    expect(result.code).not.toBe(0)
  })

  // Another process can really take the port of either case. The fixture then does not get to its
  // foreign server, and only the next attempt does.
  it('starts again when a foreign server answered for the server of the suite', async ({
    expect,
    onTestFailed,
  }) => {
    const result = await suite(onTestFailed, { REPEAT_CASE: 'foreign-once' })
    expect(result.stdout).toContain('is not a server of this run: another process took its port')
    const at = result.stderr.indexOf('a foreign server answers')
    expect(at).toBeGreaterThanOrEqual(0)
    // From the foreign server on: its attempt ends in a repeat, without a failed bind.
    const [foreignAttempt, ...later] = result.stderr.slice(at).split('A port was taken before')
    expect(later.length).toBeGreaterThanOrEqual(1)
    expect(foreignAttempt).not.toContain('EADDRINUSE')
    expect(result.stdout.match(/1 passed/g)).toHaveLength(1)
    expect(result.code).toBe(0)
  })

  it('runs no test against a foreign server without the wrapper', async ({ expect, onTestFailed }) => {
    const result = await suite(onTestFailed, { REPEAT_CASE: 'foreign-once' }, { wrapped: false })
    // The message of the check, or of a failed bind when the port was really taken.
    expect(portWasTaken(result.output)).toBe(true)
    expect(result.stdout).not.toMatch(/Running \d+ tests? using/)
    expect(result.code).not.toBe(0)
  })

  it('gives up after 3 attempts when the port stays taken', async ({ expect, onTestFailed }) => {
    const holder = await holdPort(200)
    try {
      const result = await suite(onTestFailed, { E2E_REPEAT_PORT: holder.port })
      expect(result.stdout.match(/is already used/g)).toHaveLength(3)
      expect(result.repeats).toEqual(['2', '3'])
      expect(result.code).not.toBe(0)
    } finally {
      holder.close()
    }
  })

  it('does not repeat another failure of a start', async ({ expect, onTestFailed }) => {
    // The server of this case never listens, so nothing else must answer on its port.
    const holder = await holdPort(404)
    try {
      const result = await suite(onTestFailed, { REPEAT_CASE: 'other-failure', E2E_REPEAT_PORT: holder.port })
      expect(repeatedAfter(result.output, 'the server is broken')).toBe(false)
      expect(result.code).not.toBe(0)
    } finally {
      holder.close()
    }
  })

  it('does not repeat a failed test that names a taken port', async ({ expect, onTestFailed }) => {
    const result = await suite(onTestFailed, { REPEAT_CASE: 'failing-test' })
    expect(result.stdout).toContain('EADDRINUSE')
    expect(result.stdout).toContain('1 failed')
    expect(repeatedAfter(result.output, 'Running 1 test')).toBe(false)
    expect(result.code).not.toBe(0)
  })

  it.for([
    ['SIGTERM', 'while its tests run', 'slow-test', 'the test is running'],
    ['SIGHUP', 'while its tests run', 'slow-test', 'the test is running'],
    ['SIGTERM', 'while a server starts', 'slow-start', 'the server is starting'],
  ] as const)('lets the server clean up on %s %s', async ([signal, , name, at], { expect, onTestFailed }) => {
    // The server of slow-start never listens either. The one of slow-test binds its port itself.
    const holder = name === 'slow-start' ? await holdPort(404) : undefined
    try {
      const env = { REPEAT_CASE: name, ...(holder && { E2E_REPEAT_PORT: holder.port }) }
      const result = await suite(onTestFailed, env, { stop: { at, signal } })
      expect(result.cleaned).toBe(true)
      expect(result.afterSignal?.match(repeat)).toBeNull()
      expect(result.code).toBe(130)
    } finally {
      holder?.close()
    }
  })

  it('sends one SIGINT, waits for the command and does not start it again', async ({
    expect,
    onTestFailed,
  }) => {
    // Takes a while to stop, as the stack does, and then fails like a taken port.
    const command = `
      let count = 0
      process.on('SIGINT', () => {
        count++
        setTimeout(() => { console.log('cleaned up after ' + count); process.exit(1) }, 500)
      })
      console.log('EADDRINUSE')
      setInterval(() => {}, 1000)
    `
    let sent = false
    const result = await run(
      onTestFailed,
      [wrapper, process.execPath, '-e', command],
      {},
      (_output, kill) => {
        if (sent) return
        sent = true
        kill('SIGTERM')
        setTimeout(() => kill('SIGHUP'), 100)
      },
    )
    expect(result.stdout).toContain('cleaned up after 1')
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
    [
      'own-server.ts',
      'Error: http://127.0.0.1:41000/health is not a server of this run: another process took its port',
    ],
    ['color codes', 'listen \u001b[31mEADDR\u001b[39m\u001b[1mINUSE\u001b[22m'],
  ])('knows the message of %s', (_name, output) => {
    expect(portWasTaken(output)).toBe(true)
  })

  it.each([
    ['another failed start', 'Error: Process from config.webServer was not able to start. Exit code: 1'],
    // Playwright prints the source around an error.
    ['the source of own-server.ts', 'throw new Error(`${url} is not a server of this run`)'],
    ['a server without an answer', 'Error: http://127.0.0.1:41000/health did not answer in 20 seconds'],
  ])('does not take %s for it', (_name, output) => {
    expect(portWasTaken(output)).toBe(false)
  })
})
