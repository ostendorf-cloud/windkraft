// SPDX-License-Identifier: Elastic-2.0

// Runs a browser suite, or the screenshot script, and starts it again when a port was taken.
//
//   node e2e/repeat-start.ts <command> [argument …]
//
// e2e/ports.ts picks free ports and closes them again. The servers bind them later, so another
// process can take one in between. The ports are fixed in the environment of the process that
// picked them, and the addresses depend on each other, so the whole command starts again. This
// wrapper sets no E2E_*_PORT, so each attempt picks new ones.
//
// It starts again only when the command failed, no test had started and the output names a taken
// port: a server could not bind it, or a foreign server answered on it (e2e/own-server.ts). A
// failed test is never repeated.
import { type ChildProcess, spawn } from 'node:child_process'
import { constants } from 'node:os'
import { stripVTControlCharacters } from 'node:util'

const attempts = 3

const takenPort = [
  // Node, then Go.
  /EADDRINUSE/,
  /address already in use/,
  // Docker.
  /port is already allocated/,
  // Playwright, when something answers on the address of a server before it starts it.
  /is already used, make sure that nothing is running/,
  // own-server.ts, when a foreign server answered for one of the suite. With the address, as
  // Playwright prints the source around an error, which holds the message without one.
  /https?:\/\/\S+ is not a server of this run/,
]

export function portWasTaken(output: string): boolean {
  const plain = stripVTControlCharacters(output)
  return takenPort.some((message) => message.test(plain))
}

// The line of the `list` reporter before the first test.
function testsStarted(stdout: string): boolean {
  return /^Running \d+ tests? using /m.test(stripVTControlCharacters(stdout))
}

interface Attempt {
  code: number
  repeat: boolean
}

let running: ChildProcess | undefined
let interrupted = false

function attempt(command: string, args: string[], env: NodeJS.ProcessEnv): Promise<Attempt> {
  return new Promise((resolve) => {
    const child = spawn(command, args, { env, stdio: ['inherit', 'pipe', 'pipe'] })
    running = child
    // Kept up to the start of the tests. Each stream on its own, so a chunk of one does not
    // split a message of the other.
    let stdout = ''
    let stderr = ''
    let started = false
    child.stdout.on('data', (chunk: Buffer) => {
      if (started) return
      stdout += chunk.toString()
      started = testsStarted(stdout)
      if (started) stdout = stderr = ''
    })
    child.stderr.on('data', (chunk: Buffer) => {
      if (!started) stderr += chunk.toString()
    })
    child.stdout.pipe(process.stdout, { end: false })
    child.stderr.pipe(process.stderr, { end: false })
    child.on('error', (error) => console.error(`${command} did not start: ${error.message}`))
    child.on('close', (code, signal) => {
      const status = signal ? 128 + constants.signals[signal] : (code ?? 1)
      const taken = portWasTaken(stdout) || portWasTaken(stderr)
      resolve({ code: status, repeat: status !== 0 && !started && taken })
    })
  })
}

async function run(command: string, args: string[]): Promise<number> {
  // Playwright stops its servers on SIGINT only, and ends at once on SIGTERM and SIGHUP, which
  // would leave the stack and its PostgreSQL running. So these two go on as SIGINT. A SIGINT of
  // the terminal reaches the whole group already, and Playwright may take a second one as a forced
  // stop, so the command gets at most one. In each case the wrapper waits for the command.
  for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP'] as const) {
    process.on(signal, () => {
      if (signal !== 'SIGINT' && !interrupted) running?.kill('SIGINT')
      interrupted = true
    })
  }
  const env = { ...process.env }
  for (const key of Object.keys(env)) {
    if (/^(WINDKRAFT_|GIT_)/.test(key)) delete env[key]
  }
  // Through a pipe the command would drop its colors.
  if (process.stdout.isTTY && env.FORCE_COLOR === undefined && env.NO_COLOR === undefined)
    env.FORCE_COLOR = '1'

  for (let number = 1; ; number++) {
    const { code, repeat } = await attempt(command, args, env)
    if (!repeat || interrupted || number === attempts) return code
    console.error(
      `A port was taken before its server used it. Starting again with new ports (attempt ${number + 1} of ${attempts}).`,
    )
  }
}

if (import.meta.main) {
  const [command, ...args] = process.argv.slice(2)
  if (!command) {
    console.error('usage: node e2e/repeat-start.ts <command> [argument …]')
    process.exitCode = 2
  } else {
    // Not process.exit: output that still waits in a pipe must get through.
    process.exitCode = await run(command, args)
  }
}
