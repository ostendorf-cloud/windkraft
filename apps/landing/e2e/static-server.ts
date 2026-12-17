// Serves the static build for the browser tests the way the file server of the image does in the
// mode site: a path that is no file and no directory with an index.html answers 404 with the page
// 404.html. The image and its policy are tested by `task check:image-run`.
import { createServer } from 'node:http'
import { readFile, stat } from 'node:fs/promises'
import { extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'

const port = Number(process.env.E2E_LANDING_PORT ?? 4273)
const root = fileURLToPath(new URL('../.output/public', import.meta.url))

const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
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
  const url = new URL(request.url ?? '/', `http://127.0.0.1:${port}`)
  // The file server of the image generates this file from its environment. The test server does it
  // from E2E_SITE_CONFIG, a JSON object, so the tests can run with and without settings.
  if (url.pathname === '/site-config.json') {
    response.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-cache' })
    response.end(process.env.E2E_SITE_CONFIG ?? '{}')
    return
  }
  const file = await find(url.pathname)
  const status = file ? 200 : 404
  const path = file ?? join(root, '404.html')
  response.writeHead(status, { 'Content-Type': types[extname(path)] ?? 'application/octet-stream' })
  response.end(await readFile(path))
}).listen(port, '127.0.0.1', () => {
  console.log(`Landing page on http://127.0.0.1:${port}`)
})
