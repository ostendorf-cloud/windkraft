// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { formatRules, parseRules, ruleBytes } from '../app/utils/rules-text'

const project = (id: string, repository_url: string, archived = false) => ({
  id,
  name: id,
  repository_url,
  archived,
})
const shop = project('shop', 'git@github.com:Example/Shop-API.git')
const rule = (text: string, project_id: string | null = null, enabled = true) => ({
  text,
  project_id,
  project_name: project_id,
  enabled,
})
const added = (text: string, projects = [shop]) =>
  parseRules(text, projects, []).added.map((r) => [r.project_id, r.text])
const states = (text: string, projects = [shop], existing = [] as ReturnType<typeof rule>[]) =>
  parseRules(text, projects, existing).lines.map((line) => line.state)

describe('the format', () => {
  it.each([
    ['', []],
    ['\n  \r\n-\n- \n', []],
    ['Ask first.\r\n', [[null, 'Ask first.']]],
    ['- Ask first.', [[null, 'Ask first.']]],
    ['* Ask first.', [[null, 'Ask first.']]],
    ['- - Ask first.', [[null, '- Ask first.']]],
    ['-Ask first.', [[null, '-Ask first.']]],
    ['  Ask \t  first.  ', [[null, 'Ask first.']]],
    ['#1 counts.', [[null, '#1 counts.']]],
    ['- ## Not a heading', [[null, '## Not a heading']]],
    [
      'All.\n## git@github.com:example/shop-api.git\nOne.',
      [
        [null, 'All.'],
        ['shop', 'One.'],
      ],
    ],
  ])('reads %j', (text, want) => {
    expect(added(text)).toEqual(want)
  })

  it.each([
    'git@github.com:example/shop-api.git',
    'git@github.com:EXAMPLE/SHOP-API',
    'https://github.com/example/shop-api',
    'https://github.com/Example/Shop-Api.git',
  ])('finds the project of %s', (address) => {
    expect(added(`## ${address}\nOne.`)).toEqual([['shop', 'One.']])
  })

  it.each(['# Rules', '### git@github.com:example/shop-api.git', '## Rules of the shop', '## ', '#'])(
    'takes %j as no project heading and never as a rule',
    (heading) => {
      const parsed = parseRules(`${heading}\nOne.`, [shop], [])
      expect(parsed.lines.map((l) => [l.kind, l.state, l.projectId])).toEqual([
        ['heading', 'notHeading', undefined],
        ['rule', null, undefined],
      ])
      expect(parsed.added).toEqual([])
      expect(parsed.refusal).toEqual({ reason: 'line', line: 1, state: 'notHeading' })
    },
  )

  it('refuses an unknown and an ambiguous address at the heading', () => {
    expect(states('## git@github.com:example/other\nOne.')).toEqual(['unknownProject', null])
    const twice = [shop, project('copy', 'https://github.com/example/shop-api')]
    expect(states('## git@github.com:example/shop-api\nOne.', twice)).toEqual(['ambiguousProject', null])
  })

  it('looks among the archived projects only when no other matches', () => {
    const old = project('old', shop.repository_url, true)
    const heading = '## git@github.com:example/shop-api\nOne.'
    expect(added(heading, [old, shop])).toEqual([['shop', 'One.']])
    expect(added(heading, [old])).toEqual([['old', 'One.']])
    expect(states(heading, [old, project('older', shop.repository_url, true)])[0]).toBe('ambiguousProject')
  })

  it('marks a rule that is there already, also one that is off, and one that stands twice', () => {
    const existing = [rule('Ask  first.', null, false), rule('Wait.', 'shop')]
    const text = 'Ask first.\nWait.\nWait.\n## git@github.com:example/shop-api\nWait.\nAsk first.'
    expect(states(text, [shop], existing)).toEqual(['exists', null, 'exists', 'exists', null])
    expect(parseRules('Ask first.', [], existing).refusal).toEqual({ reason: 'nothingNew' })
  })

  it('counts characters as code points', () => {
    const parsed = parseRules(`${'🚀'.repeat(500)}\n${'x'.repeat(501)}`, [], [])
    expect(parsed.lines.map((l) => [l.chars, l.state])).toEqual([
      [500, null],
      [501, 'tooLong'],
    ])
  })
})

describe('the bounds', () => {
  it('counts 18 bytes for all projects and 50 for one', () => {
    expect(ruleBytes('ä🚀', null)).toBe(6 + 18)
    expect(ruleBytes('ä🚀', 'shop')).toBe(6 + 50)
    const parsed = parseRules('New.', [], [rule('On.'), rule('Off.', null, false)])
    expect(parsed.bytes).toBe(3 + 18 + 4 + 18)
  })

  it('refuses more than 100 rules, those that are off included', () => {
    const existing = Array.from({ length: 99 }, (_, i) => rule(`r${i}`, null, false))
    expect(parseRules('One.', [], existing).refusal).toBeNull()
    expect(parseRules('One.\nTwo.', [], existing).refusal).toEqual({ reason: 'tooMany' })
  })

  it('refuses more than 16,000 bytes', () => {
    // 32 rules of 482 bytes each take 500 bytes: 16,000 in all.
    const text = (n: number) =>
      Array.from({ length: n }, (_, i) => `${i}`.padStart(2, '0') + 'x'.repeat(480)).join('\n')
    expect(parseRules(text(32), [], []).refusal).toBeNull()
    expect(parseRules(text(32), [], []).bytes).toBe(16000)
    expect(parseRules(`${text(32)}\ny`, [], []).refusal).toEqual({ reason: 'tooBig' })
  })
})

describe('the export', () => {
  const api = project('api', 'https://github.com/example/api')
  const rules = [
    rule('For the shop.', 'shop'),
    rule('- starts like a list'),
    rule('* starts with a star'),
    rule('## starts like a heading', 'api'),
    rule('Off.', null, false),
    rule('Second for the shop.', 'shop'),
  ]

  it('writes the rules for all first, then a block per repository', () => {
    expect(formatRules(rules, [shop, api])).toBe(
      [
        '- - starts like a list',
        '- * starts with a star',
        '',
        `## ${shop.repository_url}`,
        '- For the shop.',
        '- Second for the shop.',
        '',
        `## ${api.repository_url}`,
        '- ## starts like a heading',
        '',
      ].join('\n'),
    )
  })

  it('reads back what it wrote', () => {
    const back = parseRules(formatRules(rules, [shop, api]), [shop, api], []).added
    const sorted = (list: { text: string; project_id: string | null }[]) =>
      list.map((r) => `${r.project_id} ${r.text}`).sort()
    expect(sorted(back)).toEqual(sorted(rules.filter((r) => r.enabled)))
  })

  it('never writes the rule of a project it does not know as one for all', () => {
    const parsed = parseRules(formatRules([rule('Theirs.', 'gone')], []), [], [])
    expect(parsed.added).toEqual([])
  })
})
