// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import vm from 'node:vm'
import { ApiError } from '@windkraft/api-client'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  keyToBytes,
  pushState,
  isForeign,
  readStored,
  storageKey,
  subscriptionBody,
  writeStored,
} from '../app/utils/push'
import {
  awayFromInput,
  isQuietRange,
  runningAbsence,
  toLocalInput,
} from '../app/utils/notification-preferences'
import { forgetSubscription, reconcileSubscription } from '../app/utils/push-device'
import { needsResync, queryKeysForEvents } from '../app/utils/live-events'

const require = createRequire(import.meta.url)
// The service worker is a classic script, not a module. The test runs it in a context of its own, where
// `module` exists, and takes the pure functions it exports there.
const sandbox = { module: { exports: {} as Record<string, unknown> }, URL }
vm.runInNewContext(readFileSync(new URL('../public/sw.js', import.meta.url), 'utf8'), sandbox)
const worker = sandbox.module.exports as unknown as {
  pickLocale: (locale: string, texts: Record<string, unknown>) => string
  fill: (text: string, values: Record<string, unknown>) => string
  fallbackNotification: (
    payload: Record<string, unknown> | null,
    base?: string,
  ) => {
    title: string
    options: { tag: string; data: { url: string }; renotify?: boolean; requireInteraction?: boolean }
  }
  taskPath: (address: string) => string | null
  findTaskWindow: (windows: { url: string }[], address: string) => { url: string } | null
  buildNotification: (
    payload: Record<string, unknown>,
    texts: Record<string, { reasons: Record<string, string> }>,
    base?: string,
  ) => {
    title: string
    options: {
      body: string
      tag: string
      data: { url: string }
      lang: string
      renotify?: boolean
      requireInteraction?: boolean
    }
  }
}
const texts = require('../public/push-texts.json') as Record<
  string,
  { reasons: Record<string, string>; causes: Record<string, string> }
>

describe('keyToBytes', () => {
  it('reads a base64url key', () => {
    expect([...keyToBytes('AQID')]).toEqual([1, 2, 3])
    expect([...keyToBytes('-_8')]).toEqual([251, 255])
  })
})

describe('subscriptionBody', () => {
  it('takes the endpoint, the keys and the locale', () => {
    expect(
      subscriptionBody({ endpoint: 'https://push.example/abc', keys: { p256dh: 'k', auth: 'a' } }, 'de-DE'),
    ).toEqual({ endpoint: 'https://push.example/abc', keys: { p256dh: 'k', auth: 'a' }, locale: 'de-DE' })
  })

  it('refuses a subscription that lacks a part', () => {
    expect(subscriptionBody({ endpoint: 'https://x', keys: { p256dh: 'k' } }, 'en-US')).toBeNull()
    expect(subscriptionBody({ keys: { p256dh: 'k', auth: 'a' } }, 'en-US')).toBeNull()
  })
})

describe('pushState', () => {
  const ok = {
    hasServiceWorker: true,
    hasPushManager: true,
    hasNotification: true,
    permission: 'default' as const,
  }

  it('says what the setting shows', () => {
    expect(pushState({ ...ok, hasPushManager: false }, 'key', false)).toBe('unsupported')
    expect(pushState(ok, null, false)).toBe('unconfigured')
    expect(pushState({ ...ok, permission: 'denied' }, 'key', false)).toBe('denied')
    expect(pushState(ok, 'key', false)).toBe('off')
    expect(pushState({ ...ok, permission: 'granted' }, 'key', true)).toBe('on')
  })

  it('asks for the Home Screen on an iPhone that has no push in the browser', () => {
    const none = { ...ok, hasPushManager: false, hasNotification: false }
    expect(pushState({ ...none, standalone: false }, null, false)).toBe('install')
    // On the Home Screen already, or no iPhone: there is nothing to add.
    expect(pushState({ ...none, standalone: true }, null, false)).toBe('unsupported')
    expect(pushState(none, null, false)).toBe('unsupported')
    expect(pushState({ ...ok, standalone: false }, 'key', false)).toBe('off')
  })
})

describe('quiet hours and the absence', () => {
  const now = Date.parse('2026-12-23T12:00:00Z')

  it('needs two different times', () => {
    expect(isQuietRange('22:00', '07:00')).toBe(true)
    expect(isQuietRange('07:00', '07:00')).toBe(false)
    expect(isQuietRange('', '07:00')).toBe(false)
  })

  it('takes an end in the future only', () => {
    const later = toLocalInput('2026-12-24T08:30:00Z')
    expect(awayFromInput(later, now)).toBe('2026-12-24T08:30:00.000Z')
    expect(awayFromInput(toLocalInput('2026-12-23T11:00:00Z'), now)).toBeNull()
    expect(awayFromInput('', now)).toBeNull()
    expect(toLocalInput(null)).toBe('')
  })

  it('drops an absence that is over, so that the next save is not refused', () => {
    expect(runningAbsence('2026-12-23T13:00:00Z', now)).toBe('2026-12-23T13:00:00Z')
    expect(runningAbsence('2026-12-23T12:00:00Z', now)).toBeNull()
    expect(runningAbsence(null, now)).toBeNull()
  })
})

describe('the stored subscription', () => {
  const memory = () => {
    const data = new Map<string, string>()
    return {
      data,
      getItem: (key: string) => data.get(key) ?? null,
      setItem: (key: string, value: string) => void data.set(key, value),
      removeItem: (key: string) => void data.delete(key),
    }
  }

  it('keeps the id with the person it belongs to', () => {
    const storage = memory()
    writeStored(storage, { id: 'abc', user: 'u1' })
    expect(readStored(storage)).toEqual({ id: 'abc', user: 'u1' })
    expect(storage.data.has(storageKey)).toBe(true)
    writeStored(storage, null)
    expect(readStored(storage)).toBeNull()
  })

  it('ignores an old value without a person and junk', () => {
    const storage = memory()
    storage.data.set(storageKey, 'abc')
    expect(readStored(storage)).toBeNull()
    storage.data.set(storageKey, JSON.stringify({ id: 'abc' }))
    expect(readStored(storage)).toBeNull()
  })

  it('knows a subscription of somebody else', () => {
    expect(isForeign({ id: 'a', user: 'u1' }, 'u1')).toBe(false)
    expect(isForeign({ id: 'a', user: 'u1' }, 'u2')).toBe(true)
    expect(isForeign(null, 'u1')).toBe(true)
    expect(isForeign({ id: 'a', user: 'u1' }, undefined)).toBe(true)
  })

  it('works without storage', () => {
    const blocked = {
      getItem: () => {
        throw new Error('blocked')
      },
      setItem: () => {
        throw new Error('blocked')
      },
      removeItem: () => {
        throw new Error('blocked')
      },
    }
    expect(readStored(blocked)).toBeNull()
    expect(() => writeStored(blocked, { id: 'x', user: 'u' })).not.toThrow()
    expect(readStored(undefined)).toBeNull()
  })
})

describe('the service worker', () => {
  const payload = {
    task_id: 't1',
    task_number: 42,
    title: 'Fix the login',
    reason: 'human_step',
    locale: 'de-DE',
  }

  it('builds the text from the reason, in the locale of the payload', () => {
    const note = worker.buildNotification(payload, texts)
    expect(note.title).toBe('Aufgabe 42 wartet auf deine Antwort')
    expect(note.options.body).toBe('Fix the login')
    expect(note.options.tag).toBe('task-t1')
  })

  it('opens the task below the base path of the app', () => {
    expect(worker.buildNotification(payload, texts, '/app/').options.data.url).toBe('/app/de-DE/tasks/t1')
    expect(worker.fallbackNotification({ title: 'x' }, '/app/').options.data.url).toBe('/app/')
  })

  it('opens the task in that locale', () => {
    expect(worker.buildNotification(payload, texts).options.data.url).toBe('/de-DE/tasks/t1')
    expect(worker.buildNotification({ ...payload, locale: 'en-US' }, texts).options.data.url).toBe(
      '/en-US/tasks/t1',
    )
  })

  it('finds a locale of the same language, else the first one', () => {
    expect(worker.pickLocale('de-AT', texts)).toBe('de-DE')
    expect(worker.pickLocale('fr-FR', texts)).toBe(Object.keys(texts)[0])
  })

  it('has a text for every reason and a fallback for a new one', () => {
    for (const locale of Object.keys(texts)) {
      expect(texts[locale]?.reasons.human_step).toBeTruthy()
      expect(texts[locale]?.reasons.needs_attention).toBeTruthy()
    }
    const note = worker.buildNotification({ ...payload, reason: 'something_new', locale: 'en-US' }, texts)
    expect(note.title).toBe('Task 42 needs you')
  })

  it('shows the title of the payload when the texts are missing or the payload has no task', () => {
    expect(worker.buildNotification(payload, {}).title).toBe('Fix the login')
    expect(worker.buildNotification({ title: 'Something' }, texts).title).toBe('Something')
    expect(worker.fallbackNotification({ ...payload }).options.data.url).toBe('/de-DE/tasks/t1')
  })

  it('uses the app name for the manifest and the fallback notification', () => {
    const manifest = JSON.parse(readFileSync(new URL('../public/manifest.json', import.meta.url), 'utf8'))
    for (const locale of ['en-US', 'de-DE']) {
      const file = new URL('../i18n/locales/' + locale + '.json', import.meta.url)
      const { app } = JSON.parse(readFileSync(file, 'utf8'))
      expect(app.name).toBe('Windkraft')
      expect(manifest).toMatchObject({ name: app.name, short_name: app.name })
      expect(worker.buildNotification(null as never, texts).title).toBe(app.name)
    }
  })

  it('finds the window of a task in any language and no other window', () => {
    const windows = [
      { url: 'https://app.example/en-US/tasks' },
      { url: 'https://app.example/en-US/tasks/t2' },
      { url: 'https://app.example/en-US/tasks/t1?x=1' },
    ]
    expect(worker.findTaskWindow(windows, 'https://app.example/de-DE/tasks/t1')).toBe(windows[2])
    expect(worker.findTaskWindow(windows, 'https://app.example/de-DE/tasks/t9')).toBeNull()
    expect(worker.findTaskWindow(windows, 'https://app.example/')).toBeNull()
    expect(worker.taskPath('/en-US/tasks/abc')).toBe('abc')
  })

  it.each([
    [
      'github_login',
      '',
      'replace the GitHub login of build-01',
      'Ersetze die GitHub-Zugangsdaten von build-01',
    ],
    ['runner_token', '', 'replace the runner token of build-01', 'Ersetze das Runner-Token von build-01'],
    ['variable', 'DB_PASSWORD', 'replace DB_PASSWORD on build-01', 'Ersetze DB_PASSWORD auf build-01'],
    ['pattern', 'npm token', 'build-01: npm token, from a login', 'build-01 abgefangen: npm token'],
  ])('names the login of a caught secret from %s, with and without a task', (source, name, en, de) => {
    const secret = { source, name, runner: 'build-01' }
    const caught = { ...payload, reason: 'secret_caught', secret }
    const without = { ...caught, task_id: null, task_number: null, title: '' }
    for (const [locale, want] of [
      ['en-US', en],
      ['de-DE', de],
    ]) {
      const note = worker.buildNotification({ ...caught, locale }, texts)
      expect(note.title).toContain(want)
      expect(note.options.tag).toBe(`secret-build-01-${source}-${name}`)
      expect(note.options.data.url).toBe(`/${locale}/tasks/t1`)
      const alone = worker.buildNotification({ ...without, locale }, texts, '/app/')
      expect(alone.title).toContain(want)
      expect(alone.options.data.url).toBe(`/app/${locale}`)
    }
  })

  it.each([
    ['en-US', '3 new notifications', 'Fix the login and 2 more'],
    ['de-DE', '3 neue Benachrichtigungen', 'Fix the login und 2 weitere'],
  ])('shows several items as one that leads to the inbox, in %s', (locale, title, body) => {
    const grouped = { title: 'Fix the login', reason: 'grouped', count: 3, level: 'important', locale }
    const note = worker.buildNotification(grouped, texts, '/app/')
    expect(note.title).toBe(title)
    expect(note.options).toMatchObject({
      body,
      tag: 'grouped',
      renotify: true,
      data: { url: `/app/${locale}/inbox` },
    })
    expect(note.options.requireInteraction).toBeUndefined()
    // Without the texts it still leads to the inbox.
    expect(worker.buildNotification(grouped, {}, '/app/').options.data.url).toBe(`/app/${locale}/inbox`)
  })

  it.each([
    ['en-US', 'Urgent: Task 42 waits for your answer'],
    ['de-DE', 'Dringend: Aufgabe 42 wartet auf deine Antwort'],
  ])('marks an urgent one and keeps it on the screen, in %s', (locale, title) => {
    const note = worker.buildNotification({ ...payload, level: 'urgent', locale }, texts)
    expect(note.title).toBe(title)
    expect(note.options).toMatchObject({ tag: 'task-t1', renotify: true, requireInteraction: true })
    expect(note.options.data.url).toBe(`/${locale}/tasks/t1`)
    const important = worker.buildNotification({ ...payload, level: 'important', locale }, texts)
    expect(important.options.renotify).toBeUndefined()
    expect(important.options.requireInteraction).toBeUndefined()
  })

  it('fills named placeholders and leaves unknown ones', () => {
    expect(worker.fill('Task {number} {other}', { number: 3 })).toBe('Task 3 {other}')
  })

  it.each([
    ['en-US', 'no_call', 'the outside session makes no call', 'Moved to you: 3. Still held: 2 (#12, #14)'],
    [
      'de-DE',
      'no_call',
      'Die externe Sitzung meldet sich nicht',
      'An dich weitergegeben: 3. Weiter zurückgestellt: 2 (#12, #14)',
    ],
    ['en-US', 'failed_turns', 'its turns failed', 'Moved to you: 3. Still held: 2 (#12, #14)'],
    [
      'de-DE',
      'daily_limit',
      'Das Tageslimit',
      'An dich weitergegeben: 3. Weiter zurückgestellt: 2 (#12, #14)',
    ],
  ])('says why the orchestrator does not react and what moved, %s %s', (locale, cause, why, body) => {
    const held = [
      { number: 12, title: '' },
      { number: 14, title: '' },
    ]
    const orchestrator = { cause, moved: 3, held_total: 2, held }
    const payload = {
      reason: 'orchestrator_not_reacting',
      title: '',
      level: 'important',
      locale,
      orchestrator,
    }
    const note = worker.buildNotification(payload, texts, '/app/')
    expect(note.title).toContain(why)
    expect(note.options.body).toBe(body)
    expect(note.options.data.url).toBe(`/app/${locale}/inbox`)
  })

  it('counts nothing moved and more held items than it names', () => {
    const payload = { reason: 'orchestrator_not_reacting', title: '', level: 'important', locale: 'en-US' }
    const none = { cause: 'no_call', moved: 0, held_total: 0, held: [] }
    expect(worker.buildNotification({ ...payload, orchestrator: none }, texts).options.body).toBe(
      'Moved to you: 0. Still held: 0',
    )
    const many = { cause: 'no_call', moved: 0, held_total: 11, held: [{ number: 1, title: '' }] }
    expect(worker.buildNotification({ ...payload, orchestrator: many }, texts).options.body).toBe(
      'Moved to you: 0. Still held: 11 (#1, …)',
    )
  })

  it('opens the usage reviews for a finished review', () => {
    const texts = JSON.parse(readFileSync(new URL('../public/push-texts.json', import.meta.url), 'utf8'))
    for (const [locale, title] of [
      ['en-US', 'A usage review is ready'],
      ['de-DE', 'Eine Verbrauchsprüfung ist fertig'],
    ]) {
      const payload = { reason: 'usage_review', title: '', level: 'important', locale }
      const note = worker.buildNotification(payload, texts, '/app/')
      expect(note.title).toBe(title)
      expect(note.options.tag).toBe('usage-review')
      expect(note.options.data.url).toBe(`/app/${locale}/usage/reviews`)
    }
  })

  it('says what happened to a rented server and opens the hosts', () => {
    const texts = JSON.parse(readFileSync(new URL('../public/push-texts.json', import.meta.url), 'utf8'))
    const payload = { reason: 'rental', title: 'burst-1', level: 'important' }
    for (const [locale, rental, title] of [
      ['en-US', 'unsaved_work', 'Rented server kept: work is not pushed'],
      ['en-US', 'ended', 'Rented server deleted'],
      ['de-DE', 'unreachable', 'Gemieteter Server bleibt: nicht erreichbar'],
      ['de-DE', 'cleanup_failed', 'Gemieteter Server ließ sich nicht löschen'],
      ['en-US', 'a_later_one', 'News about a rented server'],
    ]) {
      const note = worker.buildNotification({ ...payload, rental, locale }, texts, '/app/')
      expect(note.title).toBe(title)
      expect(note.options.body).toBe('burst-1')
      expect(note.options.tag).toBe('rental-burst-1')
      expect(note.options.data.url).toBe(`/app/${locale}/hosts`)
    }
  })

  it('shows a proposal, also one about no task, and opens the inbox', () => {
    const texts = JSON.parse(readFileSync(new URL('../public/push-texts.json', import.meta.url), 'utf8'))
    const proposal = { reason: 'proposal', title: '', level: 'important', locale: 'en-US' }
    const note = worker.buildNotification(proposal, texts, '/app/')
    expect(note.title).toBe('The orchestrator proposes an action')
    expect(note.options.data.url).toBe('/app/en-US/inbox')
    expect(note.options.tag).toBe('proposal')
    const about = worker.buildNotification({ ...proposal, task_id: 't1' }, texts, '/app/')
    expect(about.options.data.url).toBe('/app/en-US/inbox')
    expect(about.options.tag).toBe('proposal-t1')
  })

  it('shows a message about a runner that is not ready and opens the runners', () => {
    const note = worker.buildNotification(
      { reason: 'runner_not_ready', runner_id: 'r1', cause: 'login', title: 'workstation', locale: 'de-DE' },
      texts,
    )
    expect(note.title).toBe('Runner nicht bereit: Git-Anmeldung fehlgeschlagen')
    expect(note.options).toMatchObject({
      body: 'workstation',
      tag: 'runner-r1',
      data: { url: '/de-DE/runners' },
    })
    // Without the texts the push still shows the name and leads to the runners.
    const plain = worker.fallbackNotification({ runner_id: 'r1', title: 'workstation' }, '/app/')
    expect(plain.options).toMatchObject({ tag: 'runner-r1', data: { url: '/app/en-US/runners' } })
  })
})

describe('a message about a runner that is not connected', () => {
  const texts = JSON.parse(readFileSync(new URL('../public/push-texts.json', import.meta.url), 'utf8'))
  const payload = {
    reason: 'runner_disconnected',
    runner_id: 'r1',
    since: '2026-12-25T01:30:00Z',
    title: 'workstation',
  }

  afterEach(() => vi.unstubAllEnvs())

  it.each([
    ['en-US', 'Runner not connected since Dec 25, 2026, 2:30 AM'],
    ['de-DE', 'Runner nicht verbunden seit 25.12.2026, 02:30'],
  ])('says in %s since when in the time zone of the device and opens the runners', (locale, title) => {
    vi.stubEnv('TZ', 'Europe/Berlin')
    const note = worker.buildNotification({ ...payload, locale }, texts)
    expect(note.title).toBe(title)
    expect(note.options).toMatchObject({
      body: 'workstation',
      tag: 'runner-r1',
      data: { url: `/${locale}/runners` },
    })
  })
})

describe('resync', () => {
  it('is recognized among the events of a batch', () => {
    expect(needsResync(['task', 'resync'])).toBe(true)
    expect(needsResync(['task'])).toBe(false)
  })

  it('names no family of queries of its own', () => {
    expect(queryKeysForEvents(['resync'])).toEqual([])
  })
})

describe('forgetSubscription', () => {
  const memory = () => {
    const data = new Map<string, string>([[storageKey, JSON.stringify({ id: 'abc', user: 'u1' })]])
    return {
      data,
      getItem: (key: string) => data.get(key) ?? null,
      setItem: (key: string, value: string) => void data.set(key, value),
      removeItem: (key: string) => void data.delete(key),
    } as unknown as Storage & { data: Map<string, string> }
  }
  const api = (fail?: unknown) => ({
    calls: 0,
    async DELETE() {
      this.calls += 1
      if (fail) throw fail
    },
  })

  it('clears the stored id after the server deleted the subscription', async () => {
    const storage = memory()
    const client = api()
    expect(await forgetSubscription(client, storage)).toBe(true)
    expect(client.calls).toBe(1)
    expect(readStored(storage)).toBeNull()
  })

  it('keeps the stored id when the delete failed, so that nothing is orphaned', async () => {
    const storage = memory()
    expect(await forgetSubscription(api(new Error('network')), storage)).toBe(false)
    expect(readStored(storage)).toEqual({ id: 'abc', user: 'u1' })
  })

  it('clears it when the server does not know the subscription', async () => {
    const storage = memory()
    const gone = new ApiError('not_found', 404, 'gone', null)
    expect(await forgetSubscription(api(gone), storage)).toBe(true)
    expect(readStored(storage)).toBeNull()
  })

  it('removes the subscription of another person and leaves the own one', async () => {
    const own = memory()
    const client = api()
    await reconcileSubscription(client, own, 'u1')
    // No subscription in the browser of this test, and the id is kept: it is followed up.
    expect(client.calls).toBe(1)
    const foreign = memory()
    await reconcileSubscription(api(), foreign, 'u2')
    expect(readStored(foreign)).toBeNull()
  })
})

describe('the notification about a red default branch', () => {
  it('names the repair task in both languages', () => {
    const payload = { reason: 'default_branch_red', task_id: 'a', task_number: 7, title: 'Repair' }
    const of = (locale: string) => worker.buildNotification({ ...payload, locale }, texts).title
    expect(of('en-US')).toBe('Default branch is red: task 7 repairs it')
    expect(of('de-DE')).toBe('Standard-Branch ist rot: Aufgabe 7 repariert ihn')
  })
})
