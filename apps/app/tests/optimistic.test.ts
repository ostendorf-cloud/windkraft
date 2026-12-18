// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { createOptimisticTracker } from '../app/utils/optimistic'

describe('createOptimisticTracker', () => {
  it('goes back to the value before the change when it fails', () => {
    const tracker = createOptimisticTracker<string>()
    const change = tracker.begin('t1', 'normal')
    expect(tracker.fail('t1', change)).toBe('normal')
    tracker.settle('t1')
  })

  it('goes back to the value before the first of two quick changes', () => {
    const tracker = createOptimisticTracker<string>()
    tracker.begin('t1', 'normal')
    // The screen already shows the first change when the second one starts.
    const second = tracker.begin('t1', 'high')
    expect(tracker.fail('t1', second)).toBe('normal')
  })

  it('leaves a newer change alone when an older one fails', () => {
    const tracker = createOptimisticTracker<string>()
    const first = tracker.begin('t1', 'normal')
    tracker.begin('t1', 'high')
    expect(tracker.fail('t1', first)).toBeNull()
  })

  it('forgets a task when its changes ended', () => {
    const tracker = createOptimisticTracker<string>()
    const first = tracker.begin('t1', 'normal')
    tracker.settle('t1')
    // A new change starts from what the screen shows now.
    const next = tracker.begin('t1', 'urgent')
    expect(next).toBeGreaterThan(first)
    expect(tracker.fail('t1', next)).toBe('urgent')
  })

  it('keeps tasks apart', () => {
    const tracker = createOptimisticTracker<string>()
    const a = tracker.begin('a', 'low')
    const b = tracker.begin('b', 'high')
    expect(tracker.fail('a', a)).toBe('low')
    expect(tracker.fail('b', b)).toBe('high')
  })

  it('knows nothing of a task without a change', () => {
    expect(createOptimisticTracker<string>().fail('x', 1)).toBeNull()
  })
})
