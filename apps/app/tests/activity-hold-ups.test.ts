// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import de from '../i18n/locales/de-DE.json'
import en from '../i18n/locales/en-US.json'
import {
  chosenLines,
  findingValues,
  otherReasons,
  recordedSlots,
  taskKinds,
  taskSlots,
} from '../app/utils/activity-hold-ups'

const contract = readFileSync(fileURLToPath(new URL('../../../api/openapi.yaml', import.meta.url)), 'utf8')
const enumOf = (name: string) =>
  new RegExp(`^    ${name}:\\n      type: string\\n      enum: \\[(.+)\\]$`, 'm')
    .exec(contract)![1]!
    .split(', ')

const format = {
  duration: (s: number) => `${s}s`,
  percent: (v: number) => `${v}%`,
  unknown: 'not known',
  reason: (r: string) => r,
  quota: ({ left, account }: { left: string; account: string }) => `${left} of ${account}`,
}

describe('the texts of the contract', () => {
  for (const [language, messages] of [
    ['English', en],
    ['German', de],
  ] as const) {
    it(`has a text for every finding and kind in ${language}`, () => {
      const reading = messages.activity.reading as Record<string, string>
      for (const key of enumOf('ActivityFindingKey')) expect(reading[key], key).toBeTruthy()
      const kind = messages.activity.kind as Record<string, string>
      expect(taskKinds.map((k) => k.key)).toEqual(enumOf('TaskActivityKind'))
      for (const k of taskKinds) expect(kind[k.key], k.key).toBeTruthy()
      const reasons = messages.activity.reason as Record<string, string>
      for (const r of otherReasons) expect(reasons[r || 'none'], r).toBeTruthy()
    })

    it(`fills every placeholder of a finding in ${language}`, () => {
      const known = Object.keys(findingValues({ key: 'limit' }, format))
      const reading = messages.activity.reading as Record<string, string>
      for (const key of enumOf('ActivityFindingKey')) {
        for (const [, name] of reading[key]!.matchAll(/\{(\w+)\}/g)) expect(known, key).toContain(name)
      }
    })
  }
})

describe('findingValues', () => {
  it('turns shares into percent and names what is missing', () => {
    const values = findingValues({ key: 'owner', share: 0.5, held_seconds: 60 }, format)
    expect(values).toMatchObject({ share: '50%', held: '60s', median: 'not known', quota: '' })
  })
})

describe('chosenLines', () => {
  const series = Array.from({ length: 9 }, (_, i) => ({ key: `${i}`, label: `${i}`, values: [i * 10, null] }))

  it('keeps the seven with the highest average and counts the rest', () => {
    const { shown, hidden } = chosenLines(series, 'highest')
    expect(shown.map((s) => s.key)).toEqual(['8', '7', '6', '5', '4', '3', '2'])
    expect(hidden).toBe(2)
  })

  it('keeps the accounts with the least left', () => {
    expect(chosenLines(series, 'least').shown[0]!.key).toBe('0')
  })
})

const range = { from: '2026-12-21T00:00:00Z', to: '2026-12-21T02:00:00Z', bucket: '1h' as const }

describe('the buckets of the range', () => {
  it('leaves a bucket before the recording empty and keeps the reasons of other', () => {
    const slots = taskSlots({
      ...range,
      points: [
        { start: '2026-12-21T01:00:00Z', kind: 'other', reason: 'new', average: 1 },
        { start: '2026-12-21T01:00:00Z', kind: 'other', reason: '', average: 2 },
      ],
    })
    expect(slots[0]!.values).toEqual({})
    expect(slots[1]).toMatchObject({ values: { other: 3 }, other: { new: 1, '': 2 } })
  })

  it('adds the recorded slots of the runners and says nothing where none is recorded', () => {
    const data = {
      ...range,
      recorded_from: null,
      accounts: [],
      runners: ['a', 'b'].map((id) => ({
        runner_id: id,
        name: id,
        points: [{ start: '2026-12-21T01:00:00Z', slots: 2 }],
      })),
    }
    expect(recordedSlots(data, [Date.parse(range.from), Date.parse('2026-12-21T01:00:00Z')])).toEqual([
      null,
      4,
    ])
  })
})
