// SPDX-License-Identifier: Elastic-2.0

import { spawn } from 'node:child_process'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterAll, beforeAll, describe, expect, it, onTestFinished } from 'vitest'

const wrapper = fileURLToPath(new URL('../../app/e2e/repeat-start.ts', import.meta.url))
const servers = new URL('../scripts/servers.ts', import.meta.url).href

// A script like screenshots.ts with one server, which holds the stderr of the script. The server
// prints its process id once it runs.
let dir = ''
beforeAll(async () => {
  dir = await mkdtemp(join(tmpdir(), 'windkraft-servers-'))
  await writeFile(join(dir, 'server.mjs'), 'console.error(process.pid)\nsetInterval(() => {}, 1000)\n')
  await writeFile(
    join(dir, 'script.mjs'),
    `import { servers } from '${servers}'\n` +
      `servers(${JSON.stringify(dir)}).start('server.mjs', {})\n` +
      'setInterval(() => {}, 1000)\n',
  )
})
afterAll(() => rm(dir, { recursive: true, force: true }))

function running(pid: number): boolean {
  try {
    process.kill(pid, 0)
    return true
  } catch {
    return false
  }
}

describe('the servers of the screenshot script', () => {
  it.each(['SIGINT', 'SIGTERM', 'SIGHUP'] as const)(
    'stop on %s, so the wrapper of the script ends',
    async (signal) => {
      // A group of its own, so the SIGINT can go to all of it, as the terminal sends it.
      const child = spawn(process.execPath, [wrapper, process.execPath, join(dir, 'script.mjs')], {
        detached: true,
      })
      let stderr = ''
      let pid = 0
      child.stderr.on('data', (chunk: Buffer) => {
        stderr += chunk.toString()
        const line = /^(\d+)$/m.exec(stderr)
        if (line && !pid) {
          pid = Number(line[1])
          process.kill(signal === 'SIGINT' ? -child.pid! : child.pid!, signal)
        }
      })
      // The whole group, so a failed case leaves nothing running, also after a timeout.
      onTestFinished(() => {
        try {
          process.kill(-child.pid!, 'SIGKILL')
        } catch {
          // Nothing of the group runs any more.
        }
      })
      const code = await new Promise((resolve) => child.on('close', resolve))
      expect(pid).toBeGreaterThan(0)
      expect(code).not.toBe(0)
      await expect.poll(() => running(pid)).toBe(false)
    },
    20_000,
  )
})
