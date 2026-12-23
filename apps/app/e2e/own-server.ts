// SPDX-License-Identifier: Elastic-2.0

// Tells the servers of this run from others.
//
// The ports of e2e/ports.ts are free when they are picked, but another process can take one before
// its server binds it, and answer the ready address in its place. So each run has a value that its
// servers return, and a suite checks it before its first test. e2e/repeat-start.ts knows the
// message of a foreign server and starts the command again with new ports.
import { randomBytes } from 'node:crypto'

// The response header of the test servers (mock API and static servers).
export const runHeader = 'X-E2E-Run'

// The value of this run. Like the ports, the first load of a config makes it, and the workers and
// servers inherit it. The wrapper does not set it, so each attempt has a new one.
export function runId(): string {
  return (process.env.E2E_RUN_ID ||= randomBytes(4).toString('hex'))
}

// The instance label of the real server. It allows 20 characters.
export function instanceLabel(): string {
  return `e2e-${runId()}`
}

// The client ID of the GitHub stand-in.
export function stubClientId(): string {
  return `windkraft-e2e-${runId()}`
}

const timeout = 20_000

// Waits while the connection is refused, as the server may still start, and judges the first
// answer. Without an answer the message is another one, which leads to no repeat: it does not show
// that another process has the port.
async function check(url: string, ours: (response: Response) => boolean | Promise<boolean>) {
  const deadline = Date.now() + timeout
  for (;;) {
    let response: Response
    try {
      response = await fetch(url, {
        redirect: 'manual',
        signal: AbortSignal.timeout(Math.max(1, deadline - Date.now())),
      })
    } catch (error) {
      if (Date.now() >= deadline)
        throw new Error(`${url} did not answer in ${timeout / 1000} seconds`, { cause: error })
      await new Promise((resolve) => setTimeout(resolve, 100))
      continue
    }
    const own = await ours(response)
    // Frees the connection when the body was not read.
    if (!response.bodyUsed) await response.body?.cancel()
    if (!own) throw new Error(`${url} is not a server of this run: another process took its port`)
    return
  }
}

// A server that returns the header: the mock API and the static servers.
export function ownServer(url: string): Promise<void> {
  const id = runId()
  return check(url, (response) => response.headers.get(runHeader) === id)
}

// The real server, by its instance label.
export function ownApi(origin: string): Promise<void> {
  const label = instanceLabel()
  return check(`${origin}/v1/instance`, async (response) => {
    try {
      return ((await response.json()) as { label?: unknown } | null)?.label === label
    } catch {
      return false
    }
  })
}

// The GitHub stand-in, by its client ID: another one answers "unknown client_id".
export function ownStub(origin: string, redirectUri: string): Promise<void> {
  const query = new URLSearchParams({
    client_id: stubClientId(),
    redirect_uri: redirectUri,
    state: 'own-server',
  })
  return check(`${origin}/login/oauth/authorize?${query}`, (response) => {
    const location = response.headers.get('location') ?? ''
    return response.status === 302 && location.startsWith(`${redirectUri}?`)
  })
}
