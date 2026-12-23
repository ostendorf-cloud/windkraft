// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { priorityPlace } from '../app/utils/priority-place'

const label = (priority: string) => priority.toUpperCase()
const t = (key: string, values: Record<string, unknown>) => `${key} ${values.number} ${values.priority}`

describe('priorityPlace', () => {
  it('names the priority alone without priority groups', () => {
    expect(priorityPlace({ priority: 'high', priority_group: null }, label, t)).toBe('HIGH')
  })

  it('names the group and the priority', () => {
    const group = { number: 3, name: 'Customer work' }
    expect(priorityPlace({ priority: 'high', priority_group: group }, label, t)).toBe(
      'priorityGroup.place 3 HIGH',
    )
  })

  it('names the group of a project without one of its own', () => {
    const group = { number: 5, name: null }
    expect(priorityPlace({ priority: 'normal', priority_group: group }, label, t)).toBe(
      'priorityGroup.place 5 NORMAL',
    )
  })

  it('names urgent alone, which comes before every group', () => {
    const group = { number: 3, name: 'Customer work' }
    expect(priorityPlace({ priority: 'urgent', priority_group: group }, label, t)).toBe('URGENT')
  })
})
