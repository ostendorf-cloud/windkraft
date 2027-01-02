// SPDX-License-Identifier: Elastic-2.0

// `task web:preview`: the built web app with invented data, signed in, to look at and to save.
//
// One address on a free port of this computer serves everything: the static build, and the API from the data of
// e2e/preview-data.ts and, for everything that it leaves out, from the mock API of the browser tests. It needs
// no account, no database and no runner, and reads no settings of windkraft or Git. It runs until Ctrl+C.
//
// The static build must exist: the task builds it first. A taken port starts it again (e2e/repeat-start.ts).
import { createServer, type IncomingMessage, request as send } from 'node:http'
import { fileURLToPath } from 'node:url'
import { servers } from '../../landing/scripts/servers.ts'
import { ownServer, runHeader, runId } from './own-server.ts'
import { ports } from './ports.ts'
import { createPreviewData, previewTasks } from './preview-data.ts'

// Before the other servers start: they inherit the environment.
for (const name of Object.keys(process.env))
  if (/^(WINDKRAFT|GIT)_/.test(name)) Reflect.deleteProperty(process.env, name)

const names = ['E2E_PREVIEW_PORT', 'E2E_API_PORT', 'E2E_APP_PORT']
const { E2E_PREVIEW_PORT: port, E2E_API_PORT: apiPort, E2E_APP_PORT: appPort } = ports(names)
const origin = `http://127.0.0.1:${port}`
const run = runId()
const data = createPreviewData()

const { start, stop } = servers(fileURLToPath(new URL('..', import.meta.url)))

async function body(request: IncomingMessage): Promise<Buffer> {
  const parts: Buffer[] = []
  for await (const part of request) parts.push(part as Buffer)
  return Buffer.concat(parts)
}
function json(raw: Buffer): Record<string, unknown> {
  try {
    return JSON.parse(raw.toString() || '{}') as Record<string, unknown>
  } catch {
    // Not JSON, such as the YAML of an import: the mock API reads it.
    return {}
  }
}

const server = createServer(async (request, response) => {
  const url = new URL(request.url ?? '/', origin)
  const method = request.method ?? 'GET'
  response.setHeader(runHeader, run)
  if (url.pathname === '/config.json') {
    response.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' })
    response.end(JSON.stringify({ api_url: origin }))
    return
  }
  const toApi = url.pathname.startsWith('/v1/')
  const raw = method === 'GET' ? Buffer.alloc(0) : await body(request)
  if (toApi) {
    // The page that asks says the language of the titles.
    const german = (request.headers.referer ?? '').includes('/de-DE')
    const answer = data.answer(method, url, json(raw), german)
    if (answer) {
      const type = answer.status >= 400 ? 'application/problem+json' : 'application/json'
      response.writeHead(answer.status, { 'Content-Type': type }).end(JSON.stringify(answer.body))
      return
    }
  }
  const onward = send(
    {
      host: '127.0.0.1',
      port: toApi ? apiPort : appPort,
      path: request.url,
      method,
      // The session of the mock API: nobody has to sign in.
      headers: { ...request.headers, cookie: 'mock_session=1' },
    },
    (answer) => {
      response.writeHead(answer.statusCode ?? 502, answer.headers)
      answer.pipe(response)
    },
  )
  onward.on('error', () => {
    if (!response.headersSent) response.writeHead(502)
    response.end()
  })
  response.on('close', () => onward.destroy())
  onward.end(raw)
})
server.on('error', (error) => {
  console.error(error.message)
  process.exitCode = 1
  stop()
})

start('e2e/mock-api.ts', { E2E_API_PORT: String(apiPort), E2E_APP_ORIGIN: origin })
start('e2e/static-server.ts', { E2E_APP_PORT: String(appPort), E2E_API_URL: origin })
await ownServer(`http://127.0.0.1:${apiPort}/health`)
await ownServer(`http://127.0.0.1:${appPort}/config.json`)
await fetch(`http://127.0.0.1:${apiPort}/__mock/reset`, { method: 'POST' })
await new Promise<void>((resolve) => server.listen(port, '127.0.0.1', resolve))

const pages = [
  ['Overview', ''],
  ['Approval in the panel', `?task=${previewTasks.approval}`],
  ['Question in the panel', `?task=${previewTasks.question}`],
  ['Task on its own page', `/tasks/${previewTasks.approval}`],
  ['Tasks, list', '/tasks'],
  ['Tasks, board', '/tasks?view=board'],
  ['Runners', '/runners'],
  ['Hosts', '/runners?tab=hosts'],
] as const
const width = Math.max(...pages.map(([name]) => name.length))
const lines = ['en-US', 'de-DE'].flatMap((locale) => [
  '',
  locale,
  ...pages.map(([name, path]) => `  ${name.padEnd(width)}  ${origin}/${locale}${path}`),
])
console.log(
  [
    'The preview runs with invented data. Every entry of the menu works.',
    ...lines,
    '',
    'Language and theme: the menu below your name in the sidebar, Account.',
    'Save a page: wait until it is complete, then Ctrl+S (Cmd+S) and "Webpage, Complete".',
    'Stop: Ctrl+C.',
  ].join('\n'),
)
