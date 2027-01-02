// SPDX-License-Identifier: Elastic-2.0
import { expect, it } from 'vitest'
import { settingWrite } from '../app/utils/setting-write.ts'

it('serializes rapid edits and keeps a newer draft when the first reply arrives', async () => {
  const calls: string[] = []
  let value = 'first'
  const gate = Promise.withResolvers<undefined>()
  const queue = settingWrite(() => {
    const snapshot = value
    return async (current) => {
      calls.push(snapshot)
      await gate.promise
      if (current()) value = 'saved'
    }
  })
  const finished = queue.commit()
  for (const edit of ['second', 'third']) {
    value = edit
    queue.edit()
    void queue.commit()
  }
  expect(calls).toEqual(['first'])
  gate.resolve(undefined)
  await finished
  expect(calls).toEqual(['first', 'third'])
  expect(value).toBe('saved')
})

it('allows retry after a failed write', async () => {
  let attempts = 0
  const queue = settingWrite(() => async () => {
    if (++attempts === 1) throw new Error('offline')
  })
  await expect(queue.commit()).rejects.toThrow('offline')
  await queue.commit()
  expect(attempts).toBe(2)
})

it('sends the last valid commit while a newer invalid draft stays local', async () => {
  let draft = 'first'
  const sent: string[] = []
  const gate = Promise.withResolvers<undefined>()
  const queue = settingWrite(() => {
    const value = draft
    if (!value) return
    return async (current) => {
      sent.push(value)
      await gate.promise
      if (current()) draft = 'saved'
    }
  })
  const finished = queue.commit()
  draft = 'second'
  queue.edit()
  await queue.commit()
  draft = ''
  queue.edit()
  await queue.commit()
  gate.resolve(undefined)
  await finished
  expect(sent).toEqual(['first', 'second'])
  expect(draft).toBe('')
})

it('retries the latest submission even when its draft has changed', async () => {
  const gate = Promise.withResolvers<undefined>()
  const results: [string, boolean, boolean][] = []
  let draft = 'first'
  const queue = settingWrite(() => {
    const value = draft
    return async (current, latest) => {
      await gate.promise
      results.push([value, current(), latest()])
    }
  })
  const finished = queue.commit()
  draft = 'second'
  queue.edit()
  await queue.commit()
  draft = 'unfinished'
  queue.edit()
  gate.resolve(undefined)
  await finished
  await queue.retry()
  expect(results).toEqual([
    ['first', false, false],
    ['second', false, true],
    ['second', false, true],
  ])
})

it('commits on leaving a field only what no commit has seen', async () => {
  let draft = ''
  const sent: string[] = []
  const queue = settingWrite(() => {
    const value = draft
    return async () => {
      sent.push(value)
    }
  })
  await queue.leave()
  expect(sent).toEqual([])
  draft = 'changed'
  queue.edit()
  await queue.commit()
  await queue.leave()
  expect(sent).toEqual(['changed'])
  draft = 'cleared'
  queue.edit()
  await queue.leave()
  await queue.leave()
  expect(sent).toEqual(['changed', 'cleared'])
})

it('sends one request for two retries at once', async () => {
  let attempts = 0
  const gate = Promise.withResolvers<undefined>()
  const queue = settingWrite(() => async () => {
    if (++attempts === 1) throw new Error('offline')
    await gate.promise
  })
  await expect(queue.commit()).rejects.toThrow('offline')
  const retries = [queue.retry(), queue.retry()]
  gate.resolve(undefined)
  await Promise.all(retries)
  expect(attempts).toBe(2)
})
