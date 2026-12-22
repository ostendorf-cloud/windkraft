// SPDX-License-Identifier: Elastic-2.0

// The check of the app image (image-csp.ts) has to say what it saw when the app does not start.
// A small server of its own answers with a login page whose script request it drops.
import { spawn } from 'node:child_process'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { fileURLToPath } from 'node:url'
import { expect, test } from '@playwright/test'

const script = fileURLToPath(new URL('./image-csp.ts', import.meta.url))

// Runs the check without blocking the server of the test.
function runCheck(url: string): Promise<{ code: number | null; stderr: string }> {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [script, url], { stdio: ['ignore', 'ignore', 'pipe'] })
    let stderr = ''
    child.stderr.setEncoding('utf8').on('data', (chunk: string) => (stderr += chunk))
    child.on('error', reject)
    child.on('close', (code) => resolve({ code, stderr }))
  })
}

test('the image check reports a page whose script is lost', async () => {
  test.setTimeout(60_000)
  const server = createServer((request, response) => {
    if (request.url === '/config.json') {
      response.writeHead(200, { 'Content-Type': 'application/json' })
      response.end(JSON.stringify({ api_url: 'http://api.example.test' }))
    } else if (request.url === '/en-US/login') {
      response.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
      response.end('<!doctype html><html><head><script src="/app.js"></script></head><body></body></html>')
    } else if (request.url === '/app.js') {
      request.socket.destroy()
    } else {
      response.writeHead(204).end()
    }
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}`
  try {
    const { code, stderr } = await runCheck(url)
    expect(code, stderr).toBe(1)
    expect(stderr).toContain('image-csp: the login page: locator.waitFor: Timeout 10000ms exceeded.')
    expect(stderr).toContain(`image-csp:   page text: (empty) (${url}/en-US/login)`)
    expect(stderr).toContain('image-csp: console error: Failed to load resource:')
  } finally {
    server.closeAllConnections()
    server.close()
  }
})
