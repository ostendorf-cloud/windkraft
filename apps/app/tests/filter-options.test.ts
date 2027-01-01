// SPDX-License-Identifier: Elastic-2.0

import { expect, it } from 'vitest'
import { projectChoices } from '../app/composables/useProjectOptions'
import { releaseChoices } from '../app/composables/useReleaseOptions'
import { parseRelease } from '../app/utils/releases'

it('keeps listed names and only appends an unlisted selection', () => {
  const items = [{ id: 'a', name: 'Active' }]
  expect(projectChoices(items, 'Alle', 'a', 'Old')).toEqual([
    { value: '', label: 'Alle' },
    { value: 'a', label: 'Active' },
  ])
  expect(projectChoices(items, undefined, 'b', 'Old')).toEqual([
    { value: 'a', label: 'Active' },
    { value: 'b', label: 'Old' },
  ])
  expect(projectChoices([], undefined, 'b')).toEqual([{ value: 'b', label: 'b' }])
})
it.each([
  ['abc', ''],
  ['next', ''],
  ['v1.2.0', ''],
  ['2.0.0', '2.0.0'],
])('appends only a missing version for %s', (raw, extra) => {
  const choices = releaseChoices(['1.2.0', '1.2.0'], parseRelease(raw), 'Alle', 'Nächste')
  expect(choices.map((c) => c.value)).toEqual(['', 'next', '1.2.0', ...(extra ? [extra] : [])])
  expect(choices.slice(0, 2).map((c) => c.label)).toEqual(['Alle', 'Nächste'])
})
