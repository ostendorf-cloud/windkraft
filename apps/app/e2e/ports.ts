// SPDX-License-Identifier: Elastic-2.0

import { spawnSync } from 'node:child_process'

// Free ports for the browser suites, so two runs on one host do not collide.
//
// For each name (for example `E2E_APP_PORT`) it returns `process.env[name]` when that is set.
// Otherwise it picks a free port on 127.0.0.1 and writes it into `process.env[name]`. Playwright
// loads a config in the main process and again in every worker. The first load writes the values
// into `process.env`; the workers and the web servers inherit that environment, so every later
// load reads the same ports instead of picking new ones.
//
// A config cannot wait, so the probing is synchronous: one child process listens on all the
// sockets at once (so the ports differ), prints them as JSON and exits. A port can be taken
// between that exit and the bind of the server: the server then fails to bind it, or a foreign one
// answers for it (e2e/own-server.ts). e2e/repeat-start.ts then starts the command again, which
// picks new ports.
const probe = `
import { createServer } from 'node:net'
const count = Number(process.argv[1])
const servers = await Promise.all(
  Array.from({ length: count }, () => new Promise((resolve, reject) => {
    const server = createServer()
    server.once('error', reject)
    server.listen(0, '127.0.0.1', () => resolve(server))
  })),
)
console.log(JSON.stringify(servers.map((server) => server.address().port)))
servers.forEach((server) => server.close())
`

export function ports(names: string[]): Record<string, number> {
  const result: Record<string, number> = {}
  const missing: string[] = []
  for (const name of names) {
    const value = process.env[name]
    if (value) result[name] = Number(value)
    else missing.push(name)
  }
  if (missing.length === 0) return result

  const child = spawnSync(process.execPath, ['--input-type=module', '-e', probe, String(missing.length)], {
    encoding: 'utf8',
  })
  if (child.status !== 0) throw new Error(`could not pick free ports: ${child.stderr || child.error}`)
  const picked = JSON.parse(child.stdout) as number[]
  missing.forEach((name, i) => {
    result[name] = picked[i]!
    process.env[name] = String(picked[i])
  })
  return result
}
