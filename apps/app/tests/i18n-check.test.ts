// SPDX-License-Identifier: Elastic-2.0

import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import english from '../i18n/locales/en-US.json'
import german from '../i18n/locales/de-DE.json'
import { checkApp } from '../scripts/check-i18n'
import { runI18nCheck } from '../scripts/i18n-check-runner'
import {
  checkFamilies,
  families,
  findUnknownFamilies,
  compareLocales,
  findCalledKeys,
  findFixedText,
  findDeveloperTools,
  findOldName,
  findUndefinedKeys,
  findUnused,
  findUsage,
  flatten,
  placeholders,
  pluralForms,
} from '../scripts/i18n-check-lib'

const locale = (name: string, messages: Record<string, string>) => ({ name, messages })

describe('flatten', () => {
  it('joins nested names with dots', () => {
    expect(flatten({ a: { b: 'x', c: { d: 'y' } }, e: 'z' })).toEqual({ 'a.b': 'x', 'a.c.d': 'y', e: 'z' })
  })
})

describe('placeholders and plural forms', () => {
  it('lists the named placeholders', () => {
    expect(placeholders('{count} of {total} for {count}')).toEqual(['count', 'total'])
    expect(placeholders('none')).toEqual([])
  })

  it('counts the plural forms', () => {
    expect(pluralForms('{count} step | {count} steps')).toBe(2)
    expect(pluralForms('one text')).toBe(1)
  })
})

describe('compareLocales', () => {
  const source = locale('en-US', { a: 'A', b: '{count} step | {count} steps' })

  it('passes equal locales', () => {
    expect(
      compareLocales(source, [locale('de-DE', { b: '{count} Schritt | {count} Schritte', a: 'A' })]),
    ).toEqual([])
  })

  it('reports a missing key', () => {
    const findings = compareLocales(source, [locale('de-DE', { a: 'A' })])
    expect(findings).toEqual([{ kind: 'missing', where: 'de-DE', detail: 'b' }])
  })

  it('reports a key the source does not have', () => {
    const findings = compareLocales(source, [
      locale('de-DE', { a: 'A', b: '{count} Schritt | {count} Schritte', c: 'C' }),
    ])
    expect(findings).toEqual([{ kind: 'unknown', where: 'de-DE', detail: 'c' }])
  })

  it('reports an empty text, also in the source', () => {
    const findings = compareLocales(locale('en-US', { a: ' ' }), [locale('de-DE', { a: '' })])
    expect(findings.map((f) => `${f.kind}:${f.where}`)).toEqual(['empty:en-US', 'empty:de-DE'])
  })

  it('reports a placeholder that differs', () => {
    const findings = compareLocales(locale('en-US', { a: 'Last seen {time}' }), [
      locale('de-DE', { a: 'Zuletzt gesehen {zeit}' }),
    ])
    expect(findings).toHaveLength(1)
    expect(findings[0]).toMatchObject({ kind: 'placeholders', where: 'de-DE' })
  })

  it('reports plural forms that differ', () => {
    const findings = compareLocales(locale('en-US', { a: '{count} task | {count} tasks' }), [
      locale('de-DE', { a: '{count} Aufgaben' }),
    ])
    expect(findings).toHaveLength(1)
    expect(findings[0]).toMatchObject({ kind: 'plural', where: 'de-DE' })
  })
})

describe('unused keys', () => {
  const keys = ['nav.inbox', 'task.state.done', 'task.state.new', 'task.priority.low', 'old.key']

  it('finds a key that no code names', () => {
    const usage = findUsage([`t('nav.inbox')`, 'const text = t(`task.state.${state}`)'], keys)
    expect(findUnused(keys, usage).map((f) => f.detail)).toEqual(['task.priority.low', 'old.key'])
  })

  it('sees a key in a template attribute', () => {
    const usage = findUsage([`<A :label="t('old.key')" />`], keys)
    expect(usage.literals.has('old.key')).toBe(true)
  })

  it('sees a family that a helper names', () => {
    const usage = findUsage([`label('task.priority', item.priority)`], keys, ['task.priority'])
    expect(findUnused(keys, usage).map((f) => f.detail)).not.toContain('task.priority.low')
  })
})

describe('keys used in code', () => {
  it('finds the keys of t, te, $t and labelKey', () => {
    const source = [
      `const a = t('one.key')`,
      `if (te("two.key")) {}`,
      `<p>{{ $t('three.key') }}</p>`,
      `{ to: '/x', labelKey: 'four.key' }`,
      `const titles = { a: messageKey('six.key') }`,
      'const b = t(`five.${x}`)',
      `format('not.a.key')`,
    ].join('\n')
    expect(findCalledKeys(source).sort()).toEqual(['four.key', 'one.key', 'six.key', 'three.key', 'two.key'])
  })

  it('reports a key the source locale does not define', () => {
    const findings = findUndefinedKeys('A.vue', `t('one.key') t('two.key')`, new Set(['one.key']))
    expect(findings).toEqual([{ kind: 'undefined-key', where: 'A.vue', detail: 'two.key' }])
  })
})

describe('checkFamilies', () => {
  const family = { prefix: 'task.state', values: ['new', 'done'] }

  it('passes when every value has a text', () => {
    expect(checkFamilies(['task.state.new', 'task.state.done', 'task.state.new.x'], [family])).toEqual([])
  })

  it('fails on a new value without a text', () => {
    const findings = checkFamilies(['task.state.new'], [{ ...family, values: ['new', 'done', 'paused'] }])
    expect(findings.map((f) => f.detail)).toEqual(['no text for done', 'no text for paused'])
  })

  it('fails on a text that no value has, except the allowed extra', () => {
    const keys = ['task.state.new', 'task.state.done', 'task.state.old', 'task.state.unknown']
    const findings = checkFamilies(keys, [{ ...family, extra: ['unknown'] }])
    expect(findings.map((f) => f.detail)).toEqual(['old is not in the contract'])
  })
})

describe('findFixedText', () => {
  const wrap = (template: string) =>
    `<script setup lang="ts"></script>\n<template>\n${template}\n</template>\n`

  it('passes a template that uses keys only', () => {
    const source = wrap(
      `<div><h1>{{ t('a.b') }}</h1><button :aria-label="t('a.c')">{{ n }}</button>{{ label('task.state', s) }}</div>`,
    )
    expect(findFixedText('A.vue', source)).toEqual([])
  })

  it('finds a text node', () => {
    const findings = findFixedText('A.vue', wrap('<p>Hello there</p>'))
    expect(findings).toHaveLength(1)
    expect(findings[0]).toMatchObject({ kind: 'fixed-text', detail: 'Hello there' })
  })

  it('finds a fixed attribute', () => {
    const findings = findFixedText('A.vue', wrap('<button aria-label="Close">x</button>'))
    expect(findings.map((f) => f.detail)).toContain('aria-label="Close"')
  })

  it('finds a string literal in a bound attribute', () => {
    const findings = findFixedText('A.vue', wrap(`<button :aria-label="'Close'">{{ n }}</button>`))
    expect(findings).toHaveLength(1)
    expect(findings[0]?.detail).toContain('Close')
  })

  it('finds a string literal in an interpolation', () => {
    expect(findFixedText('A.vue', wrap(`<p>{{ 'Saved' }}</p>`))).toHaveLength(1)
  })

  it('finds a string literal in a ternary of an interpolation', () => {
    const findings = findFixedText('A.vue', wrap(`<p>{{ open ? 'Open' : t('a.closed') }}</p>`))
    expect(findings).toHaveLength(1)
    expect(findings[0]?.detail).toContain('Open')
  })

  it('allows a literal that is compared', () => {
    const source = wrap(`<p v-if="kind === 'approval'">{{ kind !== 'action' ? t('a.b') : t('a.c') }}</p>`)
    expect(findFixedText('A.vue', source)).toEqual([])
  })

  it('still finds a text next to a comparison', () => {
    const findings = findFixedText('A.vue', wrap(`<p>{{ kind === 'a' ? 'Open' : 'Closed' }}</p>`))
    expect(findings.map((f) => f.detail)).toEqual(["{{ 'Open' }}", "{{ 'Closed' }}"])
  })

  it('allows marks without letters', () => {
    expect(findFixedText('A.vue', wrap('<p>#{{ n }} · {{ m }}</p>'))).toEqual([])
  })
})

describe('product name', () => {
  it.each(['windkraft stores', 'windkraft-Web-App', 'the user windkraft uses windkraft'])(
    'flags %s',
    (title) => {
      expect(findOldName(locale('en', { title }))).toEqual([
        { kind: 'product-name', where: 'en.title', detail: title },
      ])
    },
  )

  it.each([
    'Windkraft',
    'the command windkraft',
    'Benutzer windkraft',
    '/var/lib/windkraft',
    'windkraft-runner',
    'systemd units windkraft-*',
    'https://windkraft.dev',
    'windkraft orchestrator wait',
    '@windkraft/api-client',
    'windkraft/123',
  ])('allows %s', (title) => {
    expect(findOldName(locale('en', { title }))).toEqual([])
  })
})

describe('landing page instructions', () => {
  it.each([
    'mise install',
    'task up',
    'task check:web',
    'Taskfile.yaml',
    'build from source',
    'aus dem Quellcode',
  ])('flags %s', (text) => {
    expect(findDeveloperTools('hero', text)).toMatchObject([{ kind: 'developer-tool', where: 'hero' }])
  })

  it('allows ordinary task vocabulary', () => {
    expect(findDeveloperTools('hero', 'a task waits')).toEqual([])
  })
})

describe('production translation families', () => {
  it.each([
    ['source.kind', 'linear'],
    ['activity.behind.reason', 'first_pass'],
    ['settings.runnerLogin.keySource', 'keep'],
    ['incoming.state', 'ignored'],
    ['host.operation.state', 'failed'],
    ['chat.notes.stage', 'sort'],
    ['incoming.empty', 'ignored.text'],
  ])('detects %s.%s missing in both languages', (prefix, value) => {
    const en = locale('en-US', flatten(english))
    const de = locale('de-DE', flatten(german))
    for (const catalog of [en, de]) {
      expect(checkFamilies(Object.keys(catalog.messages), families)).toEqual([])
      Reflect.deleteProperty(catalog.messages, `${prefix}.${value}`)
      expect(checkFamilies(Object.keys(catalog.messages), families)).toEqual([
        { kind: 'family', where: prefix, detail: `no text for ${value}` },
      ])
    }
    expect(compareLocales(en, [de])).toEqual([])
  })

  it.each([
    'function errorMessageKey(code: string) {\n return `new.status.${code}`\n}',
    'for (const id of [`new.status.${state}`]) if (te(id)) return t(id)',
    't(visible ? `new.status.${state}` : key)',
    't(`new.status.${state}`)',
    '<template>{{ $t(`new.status.${state}`) }}</template>',
    'const key = `new.status.${state}`; return te(key) ? t(key) : state',
    "label('new.status', state)",
    "const family = 'new.status'; label(family, value)",
    "export type LabelFamily = 'task.state' | 'new.status'",
    'const key = `new.status.${code}`; return hasMessage(key) ? { key } : null',
    "const render = useEnumLabel(); render('new.status', state)",
  ])('rejects unknown translation prefixes in %s', (source) => {
    expect(findUnknownFamilies('View.vue', source)).toEqual([
      { kind: 'family', where: 'View.vue', detail: 'unregistered prefix new.status' },
    ])
  })
  it('accepts registered choices, open step keys and unrelated interpolations', () => {
    expect(
      findUnknownFamilies(
        'View.vue',
        [
          't(`theme.${value}`)',
          't(`host.step.${key}`)',
          't(`source.kind.${kind}`)',
          "label('task.state', state)",
          'errors[`suggestion_projects.${target}`]',
          'const path = `unused.prefix.${value}`',
        ].join('\n'),
      ),
    ).toEqual([])
  })
})

describe('translation checks on disk', () => {
  it('reports the status and relative locations of locale and source errors', async ({ onTestFinished }) => {
    const root = await mkdtemp(join(tmpdir(), 'i18n-'))
    onTestFinished(() => rm(root, { recursive: true, force: true }))
    const dir = join(root, 'i18n', 'locales')
    await mkdir(dir, { recursive: true })
    await mkdir(join(root, 'app'))
    using errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    using output = vi.spyOn(console, 'log').mockImplementation(() => {})
    expect(await checkApp(root)).toBe(1)
    expect(errors).toHaveBeenCalledWith(`The source locale en-US is missing in ${join('i18n', 'locales')}.`)
    errors.mockClear()
    const page = join(root, 'app', 'Page.vue')
    await writeFile(page, "<template>{{ t('hello') }}</template>")
    await writeFile(join(dir, 'en-US.json'), '{"hello":"Hello {name}"}')
    await writeFile(join(dir, 'de-DE.json'), '{"hello":"Hallo {name}"}')
    expect(await runI18nCheck(root)).toBe(0)
    expect(output).toHaveBeenCalledWith('i18n is consistent: 1 keys in 2 locales.')
    expect(errors).not.toHaveBeenCalled()
    await writeFile(join(dir, 'de-DE.json'), '{"hello":"Hallo"}')
    await writeFile(page, "<template><p>Fixed words</p>{{ t('hello') }}</template>")
    expect(await runI18nCheck(root)).toBe(1)
    expect(errors).toHaveBeenCalledWith(expect.stringContaining('Placeholders differ: de-DE'))
    expect(errors).toHaveBeenCalledWith(
      expect.stringContaining('Fixed text in a template: ' + join('app', 'Page.vue')),
    )
    errors.mockClear()
    await writeFile(
      join(dir, 'en-US.json'),
      '{"push.message.test":"Test","push.reason.fallback":"Fallback","push.cause.test":"Test"}',
    )
    expect(await checkApp(root)).toBe(1)
    expect(errors).toHaveBeenCalledWith(expect.stringContaining('Value of the contract: en-US.task.state'))
    expect(errors).toHaveBeenCalledWith(expect.stringContaining('Value of the contract: de-DE.task.state'))
    expect(errors).not.toHaveBeenCalledWith(expect.stringContaining('Unused key: en-US: push.'))
    errors.mockClear()
    await writeFile(page, '<template>{{ t(`new.status.${state}`) }}</template>')
    expect(await checkApp(root)).toBe(1)
    expect(errors).toHaveBeenCalledWith(
      `Value of the contract: ${join('app', 'Page.vue')}: unregistered prefix new.status`,
    )
  })
})
