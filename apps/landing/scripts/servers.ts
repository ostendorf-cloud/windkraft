// SPDX-License-Identifier: Elastic-2.0

// The servers of scripts/screenshots.ts. Each way out of the script stops them: they write to its
// stderr, and e2e/repeat-start.ts of the app waits until that pipe is closed.
import { type ChildProcess, spawn } from 'node:child_process'
import { constants } from 'node:os'

export function servers(cwd: string) {
  const children: ChildProcess[] = []
  let stopping = false

  function stop() {
    stopping = true
    for (const child of children) child.kill()
  }

  // A signal would end the script at once and leave the servers running.
  for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP'] as const) {
    process.on(signal, () => {
      stop()
      process.exit(128 + constants.signals[signal])
    })
  }
  process.on('exit', stop)

  // A server says on stderr why it stopped. A taken port shows there, and the wrapper then runs
  // the script again.
  function start(script: string, env: Record<string, string>) {
    const child = spawn('node', [script], {
      cwd,
      env: { ...process.env, ...env },
      stdio: ['ignore', 'ignore', 'inherit'],
    })
    child.once('exit', (code, signal) => {
      if (stopping) return
      console.error(`${script} stopped (${signal ?? code})`)
      process.exit(1)
    })
    children.push(child)
  }

  return { start, stop }
}
