// SPDX-License-Identifier: Elastic-2.0

// Serves the static build for the browser tests the way the file server of the image does in the
// mode site: a path that is no file and no directory with an index.html answers 404 with the page
// 404.html. It writes a made-up operator into the pages. The image and its policy are tested by `task check:image-run`.
import { createServer } from 'node:http'
import { readFile, stat } from 'node:fs/promises'
import { extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'
import { runHeader } from '../../app/e2e/own-server.ts'
import { fillOperator } from './operator.ts'

const [, , directory, portArgument] = process.argv
if (!portArgument && !process.env.E2E_LANDING_PORT)
  throw new Error('E2E_LANDING_PORT is not set: playwright.config.ts picks it')
const port = Number(portArgument ?? process.env.E2E_LANDING_PORT)
if (!process.env.E2E_RUN_ID) throw new Error('E2E_RUN_ID is not set: playwright.config.ts makes it')
const run = process.env.E2E_RUN_ID
const root =
  process.env.E2E_SITE_ROOT ?? directory ?? fileURLToPath(new URL('../.output/public', import.meta.url))

const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.webp': 'image/webp',
  '.txt': 'text/plain; charset=utf-8',
  '.xml': 'application/xml',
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
  const file = await find(url.pathname)
  const status = file ? 200 : 404
  const path = file ?? join(root, '404.html')
  response.writeHead(status, { 'Content-Type': types[extname(path)] ?? 'application/octet-stream' })
  const content = await readFile(path)
  const text = ['.html', '.js', '.json'].includes(extname(path))
  response.end(text ? fillOperator(content.toString()) : content)
}).listen(port, '127.0.0.1', () => {
  console.log(`Static site on http://127.0.0.1:${port}`)
})
