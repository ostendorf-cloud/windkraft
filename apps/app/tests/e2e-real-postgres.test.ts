// SPDX-License-Identifier: Elastic-2.0

import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { chooseSource, startPrivate } from '../e2e-real/postgres.ts'

// The programs are fakes: CI has no initdb. The PATH holds only their directory.
// The names are short, because the path of the socket is limited.
let root: string
let bin: string
let calls: string

function fake(name: string, script = 'exit 0'): void {
  const file = join(bin, name)
  writeFileSync(file, `#!/bin/sh\n${script}\n`)
  chmodSync(file, 0o755)
}

/** A pg_ctl that records its calls. */
function fakePgCtl(onStart = 'exit 0'): void {
  fake('pg_ctl', `echo "$@" >> '${calls}'\ncase "$*" in *' start') ${onStart} ;; esac\nexit 0`)
}

function useTmpdir(name: string): string {
  const dir = join(root, name)
  mkdirSync(dir)
  vi.stubEnv('TMPDIR', dir)
  return dir
}

beforeEach(() => {
  root = mkdtempSync(join(tmpdir(), 'pg-'))
  bin = join(root, 'bin')
  calls = join(root, 'calls')
  mkdirSync(bin)
  vi.stubEnv('PATH', bin)
})

afterEach(() => {
  vi.unstubAllEnvs()
  rmSync(root, { recursive: true, force: true })
})

describe('the source of PostgreSQL', () => {
  it('is private without the program of COMPOSE, also when COMPOSE is set', () => {
    vi.stubEnv('COMPOSE', 'podman compose')
    expect(chooseSource()).toEqual({ source: 'private', compose: ['podman', 'compose'] })
  })

  it('is Compose with the program of COMPOSE on the PATH', () => {
    fake('podman')
    vi.stubEnv('COMPOSE', 'podman compose')
    expect(chooseSource().source).toBe('compose')
  })

  it('looks for docker when COMPOSE is not set', () => {
    vi.stubEnv('COMPOSE', undefined)
    fake('docker')
    expect(chooseSource()).toEqual({ source: 'compose', compose: ['docker', 'compose'] })
  })

  it('checks a program with a path directly and counts only executable files', () => {
    fake('engine')
    vi.stubEnv('COMPOSE', join(bin, 'engine'))
    expect(chooseSource().source).toBe('compose')
    chmodSync(join(bin, 'engine'), 0o644)
    expect(chooseSource().source).toBe('private')
  })
})

describe('the private PostgreSQL', () => {
  it.each(['initdb', 'pg_ctl'])('names mise install when only %s is there', (present) => {
    fake(present)
    expect(() => startPrivate('docker')).toThrow(/mise install/)
  })

  it('gives the URL of its socket and removes everything on stop', () => {
    const tmp = useTmpdir('t')
    fake('initdb')
    fakePgCtl()
    const server = startPrivate('docker')

    expect(server.dir.startsWith(join(tmp, 'windkraft-test-pg-'))).toBe(true)
    expect(server.url).toBe(
      `postgres://windkraft@/postgres?host=${encodeURIComponent(server.dir)}&port=5432&sslmode=disable`,
    )

    server.stop()
    expect(readFileSync(calls, 'utf8').trim().split('\n').at(-1)).toBe(
      `-D ${join(server.dir, 'data')} -m immediate -w stop`,
    )
    expect(existsSync(server.dir)).toBe(false)
  })

  it('writes a space in the directory as %20', () => {
    useTmpdir('a b')
    fake('initdb')
    fakePgCtl()
    const server = startPrivate('docker')
    expect(server.url).toContain('a%20b')
    expect(server.url).not.toContain('+')
    server.stop()
  })

  it('reports the output and the log of a failed start and removes the directory', () => {
    useTmpdir('t')
    fake('initdb')
    // $5 is the file of -l.
    fakePgCtl('echo "no start"; echo "from the log" > "$5"; exit 1')

    expect(() => startPrivate('docker')).toThrow(/no start[\s\S]*from the log/)
    const dir = readFileSync(calls, 'utf8')
      .split(' ')[1]!
      .replace(/\/data$/, '')
    expect(dir).toContain('windkraft-test-pg-')
    expect(existsSync(dir)).toBe(false)
  })

  it('refuses a socket path that is too long and removes the directory', () => {
    const tmp = useTmpdir('x'.repeat(90))
    fake('initdb')
    fakePgCtl()
    expect(() => startPrivate('docker')).toThrow(/shorter TMPDIR/)
    expect(readdirSync(tmp)).toEqual([])
  })
})
