// SPDX-License-Identifier: Elastic-2.0

// The server of the fixture suite. REPEAT_CASE says how its start goes.
import { existsSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { join } from 'node:path'
import { runHeader, runId } from '../../../e2e/own-server.ts'

const port = Number(process.env.E2E_REPEAT_PORT)

// With the value of the run unless it stands for a foreign server.
function listen(status = 200, headers: Record<string, string> = { [runHeader]: runId() }): Promise<void> {
  return new Promise((resolve, reject) => {
    const server = createServer((_request, response) => response.writeHead(status, headers).end('ok'))
    server.once('error', reject)
    server.listen(port, '127.0.0.1', () => resolve())
  })
}

// True on the first start of this run only.
function first(): boolean {
  try {
    writeFileSync(join(process.env.REPEAT_DIR!, 'started'), '', { flag: 'wx' })
    return true
  } catch {
    return false
  }
}

// Records its cleanup, as the stack removes its PostgreSQL.
process.on('SIGTERM', () => {
  writeFileSync(join(process.env.REPEAT_DIR!, 'cleaned'), '')
  process.exit(0)
})

if (process.env.REPEAT_CASE === 'other-failure') throw new Error('the server is broken')
// Never answers, so the suite is stopped while Playwright waits for it.
if (process.env.REPEAT_CASE === 'slow-start') {
  console.error('the server is starting')
  await new Promise((resolve) => setTimeout(resolve, 60_000))
}
// Takes the port before it binds it, as another process could. It answers 404 until the second
// listen() fails, so that Playwright does not take it for the running server.
if (process.env.REPEAT_CASE === 'taken-once' && first()) await listen(404)
// Answers like a foreign server and never binds one of its own, as while the own one still starts.
// Recorded only once it listens: when another process really has the port, the next attempt does
// it again.
if (process.env.REPEAT_CASE === 'foreign-once' && !existsSync(join(process.env.REPEAT_DIR!, 'started'))) {
  await listen(200, {})
  first()
  console.error('a foreign server answers')
} else await listen()
