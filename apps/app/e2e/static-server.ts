// SPDX-License-Identifier: Elastic-2.0

// Serves the static build for the browser tests, like a static host with a
// fallback to the app shell. /config.json names the mock API.
import { createServer } from 'node:http'
import { readFile, stat } from 'node:fs/promises'
import { extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'
import { runHeader } from './own-server.ts'

function required(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set: the browser suite picks it (see e2e/ports.ts)`)
  return value
}

const port = Number(required('E2E_APP_PORT'))
const apiUrl = required('E2E_API_URL')
const run = required('E2E_RUN_ID')
const root = fileURLToPath(new URL('../.output/public', import.meta.url))

const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.ico': 'image/x-icon',
  '.png': 'image/png',
  '.txt': 'text/plain; charset=utf-8',
}

async function find(pathname: string): Promise<string | null> {
  const clean = normalize(decodeURIComponent(pathname)).replace(/^(\.\.[/\\])+/, '')
  for (const candidate of [join(root, clean), join(root, clean, 'index.html')]) {
    if (!candidate.startsWith(root)) continue
    try {
      if ((await stat(candidate)).isFile()) return candidate
    } catch {
      // Try the next candidate.
    }
  }
  return null
}

createServer(async (request, response) => {
  response.setHeader(runHeader, run)
  const url = new URL(request.url ?? '/', `http://127.0.0.1:${port}`)
  if (url.pathname === '/config.json') {
    response.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' })
    response.end(JSON.stringify({ api_url: apiUrl }))
    return
  }
  const file = (await find(url.pathname)) ?? (extname(url.pathname) === '' ? join(root, '200.html') : null)
  if (!file) {
    response.writeHead(404).end()
    return
  }
  response.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream' })
  response.end(await readFile(file))
}).listen(port, '127.0.0.1', () => {
  console.log(`Static app on http://127.0.0.1:${port}`)
})
