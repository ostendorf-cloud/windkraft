// SPDX-License-Identifier: Elastic-2.0

// The stack of the browser tests against the real server (`playwright.real.config.ts`).
//
// Starts PostgreSQL through Compose in a project of its own, migrates it, and runs
// the GitHub stand-in and the server as host binaries, with the environment of
// `task dev`. Prints a line when `/readyz` of the server answers and stays up. On
// SIGTERM, SIGINT or exit it stops both binaries and removes the Compose project with
// its volume, so every run starts from an empty database and leaves nothing behind.
//
// Ports on 127.0.0.1:
//   app (started by the config), API, metrics and GitHub stand-in: free ports, picked by the
// config (e2e/ports.ts) and read here from E2E_APP_PORT, E2E_API_PORT, E2E_METRICS_PORT, E2E_STUB_PORT.
// PostgreSQL gets a free port. The app and the API use the host name localhost, so the
// browser treats them as one site and sends the session cookie.
//
// Needs bin/server and bin/githubstub (`task check:web-e2e-real` builds them) and the
// Compose command in the environment variable COMPOSE (default `docker compose`).
import { type ChildProcess, spawn, spawnSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { mkdtempSync, rmSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

function port(name: string): number {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set: playwright.real.config.ts picks it (see e2e/ports.ts)`)
  return Number(value)
}

const appPort = port('E2E_APP_PORT')
const apiPort = port('E2E_API_PORT')
const metricsPort = port('E2E_METRICS_PORT')
const stubPort = port('E2E_STUB_PORT')

const root = fileURLToPath(new URL('../../../', import.meta.url))
const compose = (process.env.COMPOSE ?? 'docker compose').trim().split(/\s+/)
const project = `windkraft-web-e2e-${randomBytes(4).toString('hex')}`
const dataDir = mkdtempSync(join(tmpdir(), 'windkraft-web-e2e-'))

const children: ChildProcess[] = []
let postgresPort = 0
let stopping = false

function composeArgs(...args: string[]): string[] {
  return [...compose.slice(1), '--project-name', project, '--file', join(root, 'compose.yaml'), ...args]
}

function runCompose(args: string[]): number {
  const result = spawnSync(compose[0]!, composeArgs(...args), {
    cwd: root,
    stdio: 'inherit',
    env: { ...process.env, POSTGRES_PORT: String(postgresPort || 5432) },
  })
  return result.status ?? 1
}

function cleanup(): void {
  if (stopping) return
  stopping = true
  for (const child of children) child.kill('SIGTERM')
  runCompose(['down', '--volumes', '--remove-orphans'])
  rmSync(dataDir, { recursive: true, force: true })
}

function fail(message: string): never {
  console.error(`web-e2e-real stack: ${message}`)
  cleanup()
  process.exit(1)
}

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const server = createServer()
    server.once('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const address = server.address()
      server.close(() =>
        address && typeof address === 'object' ? resolve(address.port) : reject(new Error('no port')),
      )
    })
  })
}

function start(name: string, binary: string, args: string[], env: Record<string, string>): ChildProcess {
  const child = spawn(join(root, 'bin', binary), args, {
    cwd: root,
    stdio: 'inherit',
    env: { ...process.env, ...env },
  })
  child.once('exit', (code, signal) => {
    if (!stopping) fail(`${name} stopped (${signal ?? code})`)
  })
  children.push(child)
  return child
}

async function waitFor(url: string, what: string): Promise<void> {
  const deadline = Date.now() + 60_000
  while (Date.now() < deadline) {
    try {
      if ((await fetch(url)).ok) return
    } catch {
      // Not up yet.
    }
    await new Promise((resolve) => setTimeout(resolve, 250))
  }
  fail(`${what} did not answer on ${url}`)
}

for (const signal of ['SIGTERM', 'SIGINT', 'SIGHUP'] as const) {
  process.on(signal, () => {
    cleanup()
    process.exit(0)
  })
}
process.on('exit', cleanup)

postgresPort = await freePort()
if (runCompose(['up', '--detach', '--wait', 'postgres']) !== 0) fail('PostgreSQL did not start')

const app = `http://localhost:${appPort}`
const api = `http://localhost:${apiPort}`
const stub = `http://localhost:${stubPort}`
const serverEnv = {
  WINDKRAFT_INSTANCE_LABEL: 'e2e',
  WINDKRAFT_INSTANCE_COLOR: 'orange',
  WINDKRAFT_DATABASE_URL: `postgres://windkraft:windkraft@127.0.0.1:${postgresPort}/windkraft?sslmode=disable`,
  WINDKRAFT_LISTEN_ADDR: `127.0.0.1:${apiPort}`,
  WINDKRAFT_METRICS_ADDR: `127.0.0.1:${metricsPort}`,
  WINDKRAFT_ALLOWED_ORIGINS: app,
  WINDKRAFT_ALLOWED_HOSTS: 'localhost,127.0.0.1',
  WINDKRAFT_LOG_LEVEL: 'warn',
  WINDKRAFT_DATA_DIR: dataDir,
  WINDKRAFT_PUBLIC_API_URL: api,
  WINDKRAFT_INSECURE_COOKIES: 'true',
  WINDKRAFT_ALLOWED_LOGINS: 'octocat',
  WINDKRAFT_GITHUB_CLIENT_ID: 'windkraft-local',
  WINDKRAFT_GITHUB_CLIENT_SECRET: 'windkraft-local-secret',
  WINDKRAFT_GITHUB_AUTHORIZE_URL: `${stub}/login/oauth/authorize`,
  WINDKRAFT_GITHUB_TOKEN_URL: `${stub}/login/oauth/access_token`,
  WINDKRAFT_GITHUB_USER_URL: `${stub}/user`,
  // The master key of the hosts: random for each run, so the keys of a run open in no other.
  WINDKRAFT_HOSTS_SECRET: randomBytes(32).toString('base64'),
}

const migrate = spawnSync(join(root, 'bin', 'server'), ['migrate'], {
  cwd: root,
  stdio: 'inherit',
  env: { ...process.env, ...serverEnv },
})
if (migrate.status !== 0) fail('the migration failed')

start('the GitHub stand-in', 'githubstub', ['serve'], {
  GITHUBSTUB_LISTEN_ADDR: `127.0.0.1:${stubPort}`,
  GITHUBSTUB_CLIENT_ID: 'windkraft-local',
  GITHUBSTUB_CLIENT_SECRET: 'windkraft-local-secret',
  GITHUBSTUB_REDIRECT_URI: `${api}/v1/auth/github/callback`,
  GITHUBSTUB_LOGIN: 'octocat',
})
start('the server', 'server', ['serve'], serverEnv)

await waitFor(`http://127.0.0.1:${apiPort}/readyz`, 'the server')
console.log(`Real stack ready: API ${api}, GitHub stand-in ${stub}, PostgreSQL on port ${postgresPort}`)

// Stay up until Playwright stops the process.
setInterval(() => undefined, 1 << 30)
