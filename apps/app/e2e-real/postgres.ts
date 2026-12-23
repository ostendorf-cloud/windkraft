// SPDX-License-Identifier: Elastic-2.0

// The PostgreSQL of the browser tests against the real server (`stack.ts`).
//
// It comes from Compose when the program named first in COMPOSE (default
// `docker compose`) is on the PATH, and otherwise from a private server, started
// with initdb and pg_ctl from the PATH in a temporary directory and removed
// afterwards. The Go tests do the same: `chooseSource` in
// `internal/db/dbtest/dbtest.go` and `startPrivate` in
// `internal/db/dbtest/private.go`. Change both places together. The directory
// prefix is the same, so the cleanup of the Go tests also removes what a killed
// browser run left behind.
import { spawnSync } from 'node:child_process'
import { accessSync, constants, mkdtempSync, readFileSync, rmSync, statSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { delimiter, isAbsolute, join } from 'node:path'

const prefix = 'windkraft-test-pg-'
// The port only names the socket file, the server listens on no address.
const socketPort = '5432'
// The longest path of a Unix socket on macOS. Linux allows a few bytes more.
const maxSocketPath = 103
const startTimeout = 90_000
const stopTimeout = 60_000

export interface PrivateServer {
  url: string
  /** The directory that holds the socket. */
  dir: string
  stop: () => void
}

function isExecutable(file: string): boolean {
  try {
    accessSync(file, constants.X_OK)
    return statSync(file).isFile()
  } catch {
    return false
  }
}

function lookPath(name: string): string | undefined {
  if (name.includes('/')) return isExecutable(name) ? name : undefined
  // A relative entry of the PATH does not count, as in Go.
  return (process.env.PATH ?? '')
    .split(delimiter)
    .filter((entry) => isAbsolute(entry))
    .map((entry) => join(entry, name))
    .find(isExecutable)
}

/** Where PostgreSQL comes from, with the Compose command. COMPOSE alone says nothing. */
export function chooseSource(): { source: 'compose' | 'private'; compose: string[] } {
  const compose = (process.env.COMPOSE?.trim() || 'docker compose').split(/\s+/)
  return { source: lookPath(compose[0]!) ? 'compose' : 'private', compose }
}

/** Runs a program and returns why it failed with its output, or nothing. */
function run(program: string, args: string[], timeout: number): string | undefined {
  const result = spawnSync(program, args, { encoding: 'utf8', timeout })
  if (result.status === 0) return undefined
  const reason = result.error?.message ?? result.signal ?? `exit status ${result.status}`
  return `${reason}\n${result.stdout ?? ''}${result.stderr ?? ''}`
}

function shellQuote(value: string): string {
  return `'${value.replaceAll("'", `'\\''`)}'`
}

/** Stops the server in dir, if one runs, and removes the directory. */
function stop(pgCtl: string, dir: string): string | undefined {
  const failure = run(pgCtl, ['-D', join(dir, 'data'), '-m', 'immediate', '-w', 'stop'], stopTimeout)
  try {
    rmSync(dir, { recursive: true, force: true })
  } catch (error) {
    return `${failure ?? ''}${(error as Error).message}`
  }
  return failure
}

/**
 * Starts a PostgreSQL of this run alone. It listens only on a Unix socket in its
 * directory, so runs cannot race for a port. engine is the container engine that
 * was not found. It blocks, as does stop(), which can so run when the process exits.
 */
export function startPrivate(engine: string): PrivateServer {
  const initdb = lookPath('initdb')
  const pgCtl = lookPath('pg_ctl')
  if (!initdb || !pgCtl) {
    throw new Error(
      `no PostgreSQL for the tests: install the container engine "${engine}", ` +
        'or put initdb and pg_ctl on the PATH (mise install)',
    )
  }

  // The directory has mode 0700, which makes "trust" safe.
  const dir = mkdtempSync(join(tmpdir(), prefix))
  const socket = join(dir, `.s.PGSQL.${socketPort}`)
  if (Buffer.byteLength(socket) > maxSocketPath) {
    rmSync(dir, { recursive: true, force: true })
    throw new Error(`the socket path ${socket} is longer than ${maxSocketPath} bytes: set a shorter TMPDIR`)
  }
  const data = join(dir, 'data')
  const log = join(dir, 'log')

  const initFailure = run(
    initdb,
    [
      ...['-D', data, '-U', 'windkraft', '--auth=trust', '--no-sync'],
      ...['--encoding=UTF8', '--locale-provider=builtin', '--locale=C.UTF-8'],
    ],
    startTimeout,
  )
  if (initFailure) {
    rmSync(dir, { recursive: true, force: true })
    throw new Error(`initdb: ${initFailure}`)
  }
  // pg_ctl hands the options to a shell. Without -l the server inherits the
  // output pipe and spawnSync does not return.
  const options =
    `-c listen_addresses='' -k ${shellQuote(dir)} -p ${socketPort}` +
    ' -c fsync=off -c synchronous_commit=off -c full_page_writes=off'
  const startFailure = run(pgCtl, ['-D', data, '-w', '-l', log, '-o', options, 'start'], startTimeout)
  if (startFailure) {
    let serverLog = ''
    try {
      serverLog = readFileSync(log, 'utf8')
    } catch {
      // pg_ctl failed before the server wrote one.
    }
    // The server may not run: only the removal of the directory matters.
    stop(pgCtl, dir)
    throw new Error(`start postgres: ${startFailure}\n${serverLog}`)
  }

  return {
    // The port is named, or PGPORT would change it.
    url: `postgres://windkraft@/postgres?host=${encodeURIComponent(dir)}&port=${socketPort}&sslmode=disable`,
    dir,
    stop: () => {
      const failure = stop(pgCtl, dir)
      if (failure) console.error(`web-e2e-real stack: stop postgres: ${failure}`)
    },
  }
}
