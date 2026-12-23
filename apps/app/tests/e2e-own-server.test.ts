// SPDX-License-Identifier: Elastic-2.0

import { createServer, type RequestListener, type Server } from 'node:http'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { instanceLabel, ownApi, ownServer, ownStub, runHeader, runId, stubClientId } from '../e2e/own-server'

const servers: Server[] = []

beforeEach(() => {
  vi.stubEnv('E2E_RUN_ID', '0123abcd')
})

afterEach(() => {
  vi.unstubAllEnvs()
  for (const server of servers.splice(0)) {
    server.closeAllConnections()
    server.close()
  }
})

function listen(handler: RequestListener, port = 0): Promise<number> {
  const server = createServer(handler)
  servers.push(server)
  return new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(port, '127.0.0.1', () => {
      const address = server.address()
      if (address && typeof address === 'object') resolve(address.port)
      else reject(new Error('no port'))
    })
  })
}

async function answering(status: number, body = '', headers: Record<string, string> = {}) {
  const port = await listen((_request, response) => response.writeHead(status, headers).end(body))
  return `http://127.0.0.1:${port}`
}

const foreign = /^http:\/\/127\.0\.0\.1:\d+\S* is not a server of this run: another process took its port$/

describe('ownServer', () => {
  it('takes the value of the run', async () => {
    await expect(ownServer(await answering(200, 'ok', { [runHeader]: '0123abcd' }))).resolves.toBeUndefined()
  })

  it.each([
    ['no value', {}],
    ['the value of another run', { [runHeader]: 'ffffffff' }],
  ])('fails on %s', async (_name, headers) => {
    await expect(ownServer(await answering(200, 'ok', headers))).rejects.toThrow(foreign)
  })

  it('waits for a server that starts to listen a moment later', async () => {
    // A port that was free a moment ago.
    const port = await listen(() => {})
    servers.pop()!.close()
    const checked = ownServer(`http://127.0.0.1:${port}`)
    await new Promise((resolve) => setTimeout(resolve, 300))
    await listen((_request, response) => response.writeHead(200, { [runHeader]: '0123abcd' }).end(), port)
    await expect(checked).resolves.toBeUndefined()
  })
})

describe('ownApi', () => {
  it('takes the label of the run', async () => {
    const origin = await answering(200, JSON.stringify({ label: instanceLabel(), color: 'orange' }))
    await expect(ownApi(origin)).resolves.toBeUndefined()
  })

  it.each([
    ['another label', '{"label":"e2e-ffffffff"}'],
    ['no label', '{"label":null}'],
    ['null', 'null'],
    ['a page', '<!doctype html><title>app</title>'],
  ])('fails on %s', async (_name, body) => {
    await expect(ownApi(await answering(200, body))).rejects.toThrow(foreign)
  })
})

describe('ownStub', () => {
  const redirect = 'http://localhost:1/v1/auth/github/callback'

  it('takes a stand-in that knows the client of the run', async () => {
    const port = await listen((request, response) => {
      const query = new URL(request.url ?? '/', 'http://localhost').searchParams
      if (query.get('client_id') !== stubClientId() || !query.get('state'))
        response.writeHead(400).end('unknown client_id')
      else response.writeHead(302, { Location: `${query.get('redirect_uri')}?code=c&state=s` }).end()
    })
    await expect(ownStub(`http://127.0.0.1:${port}`, redirect)).resolves.toBeUndefined()
  })

  it.each([
    ['an unknown client', 400, 'unknown client_id', {}],
    ['a page', 200, '<!doctype html><title>app</title>', {}],
    ['another redirect', 302, '', { Location: 'http://localhost:2/elsewhere?code=c' }],
  ])('fails on %s', async (_name, status, body, headers) => {
    await expect(ownStub(await answering(status, body, headers), redirect)).rejects.toThrow(foreign)
  })
})

describe('runId', () => {
  it('keeps a value that is set', () => {
    expect(runId()).toBe('0123abcd')
  })

  it('makes a value and keeps it', () => {
    vi.stubEnv('E2E_RUN_ID', '')
    const made = runId()
    expect(made).toMatch(/^[0-9a-f]{8}$/)
    expect(process.env.E2E_RUN_ID).toBe(made)
    expect(runId()).toBe(made)
    // The server allows 20 characters.
    expect(instanceLabel().length).toBeLessThanOrEqual(20)
  })
})
