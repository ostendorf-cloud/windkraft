// SPDX-License-Identifier: Elastic-2.0

import { createServer } from 'node:net'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { ports } from '../e2e/ports'

const names = ['E2E_TEST_PORT_A', 'E2E_TEST_PORT_B']
let saved: Record<string, string | undefined> = {}

beforeEach(() => {
  saved = Object.fromEntries(names.map((name) => [name, process.env[name]]))
  for (const name of names) Reflect.deleteProperty(process.env, name)
})

afterEach(() => {
  for (const name of names) {
    if (saved[name] === undefined) Reflect.deleteProperty(process.env, name)
    else process.env[name] = saved[name]
  }
})

async function holdPort() {
  const server = createServer()
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', resolve)
  })
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('Expected a TCP address')
  return {
    port: address.port,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  }
}

function expectValidPort(port: number) {
  expect(Number.isInteger(port)).toBe(true)
  expect(port).toBeGreaterThan(0)
  expect(port).toBeLessThanOrEqual(65535)
}

describe('ports', () => {
  it('picks different free ports and writes them into the environment', () => {
    const result = ports(names)
    expect(result.E2E_TEST_PORT_A).not.toBe(result.E2E_TEST_PORT_B)
    for (const name of names) {
      expectValidPort(result[name]!)
      expect(process.env[name]).toBe(String(result[name]))
    }
    expect(ports(names)).toEqual(result)
  })

  it('never returns a port that is taken', async () => {
    const { port: taken, close } = await holdPort()
    try {
      for (let i = 0; i < 5; i++) {
        Reflect.deleteProperty(process.env, names[0]!)
        expect(ports([names[0]!])[names[0]!]).not.toBe(taken)
      }
    } finally {
      await close()
    }
  })

  it('returns a name that is set unchanged and does not probe it', async () => {
    const { port: taken, close } = await holdPort()
    try {
      process.env[names[0]!] = String(taken)
      const result = ports(names)
      expect(result.E2E_TEST_PORT_A).toBe(taken)
      expect(process.env[names[0]!]).toBe(String(taken))
      expectValidPort(result.E2E_TEST_PORT_B!)
      expect(result.E2E_TEST_PORT_B).not.toBe(taken)
    } finally {
      await close()
    }
  })
})
