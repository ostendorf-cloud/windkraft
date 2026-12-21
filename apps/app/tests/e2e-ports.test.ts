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

function bind(port: number): Promise<() => void> {
  return new Promise((resolve, reject) => {
    const server = createServer()
    server.once('error', reject)
    server.listen(port, '127.0.0.1', () => resolve(() => server.close()))
  })
}

describe('ports', () => {
  it('picks different free ports and writes them into the environment', async () => {
    const result = ports(names)
    expect(result.E2E_TEST_PORT_A).not.toBe(result.E2E_TEST_PORT_B)
    for (const name of names) {
      expect(process.env[name]).toBe(String(result[name]))
    }
    // A test can bind them: neither is taken.
    const closers = await Promise.all(names.map((name) => bind(result[name]!)))
    closers.forEach((close) => close())
  })

  it('never returns a port that is taken', async () => {
    const first = ports([names[0]!])[names[0]!]!
    Reflect.deleteProperty(process.env, names[0]!)
    const close = await bind(first)
    try {
      for (let i = 0; i < 5; i++) {
        Reflect.deleteProperty(process.env, names[0]!)
        expect(ports([names[0]!])[names[0]!]).not.toBe(first)
      }
    } finally {
      close()
    }
  })

  it('returns a name that is set unchanged and does not probe it', () => {
    process.env[names[0]!] = '12345'
    const result = ports(names)
    expect(result.E2E_TEST_PORT_A).toBe(12345)
    expect(process.env[names[0]!]).toBe('12345')
    expect(result.E2E_TEST_PORT_B).toBeGreaterThan(0)
  })
})
