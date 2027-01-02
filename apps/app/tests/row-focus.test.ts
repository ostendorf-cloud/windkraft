// SPDX-License-Identifier: Elastic-2.0

import { effectScope, nextTick, onScopeDispose, ref, watch } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useRowFocus } from '../app/composables/useRowFocus'
import { rowsAround } from '../app/utils/row-focus'

describe('rowsAround', () => {
  it('names the rows after it in order, then those before it, the nearest first', () => {
    expect(rowsAround(['a', 'b', 'c', 'd', 'e'], 'c')).toEqual(['d', 'e', 'b', 'a'])
    expect(rowsAround(['a'], 'a')).toEqual([])
    expect(rowsAround(['a', 'b'], 'gone')).toEqual([])
  })
})

describe('useRowFocus', () => {
  /** A control of a page that holds the focus the way a browser does. */
  class Control extends EventTarget {
    isConnected = true
    constructor(readonly name: string) {
      super()
    }
    focus() {
      if (this.isConnected) page.activeElement = this
    }
    remove() {
      this.isConnected = false
      if (page.activeElement === this) page.activeElement = null
    }
  }
  const page = { activeElement: null as Control | null, querySelector: () => heading }
  let heading: Control

  beforeEach(() => {
    heading = new Control('heading')
    page.activeElement = null
    vi.stubGlobal('document', page)
    vi.stubGlobal('watch', watch)
    vi.stubGlobal('nextTick', nextTick)
    vi.stubGlobal('onScopeDispose', onScopeDispose)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  function list(...names: string[]) {
    const ids = ref(names)
    const controls = new Map(names.map((name) => [name, new Control(name)]))
    const scope = effectScope()
    const leave = scope.run(() =>
      useRowFocus(
        () => [...ids.value],
        (id) => controls.get(id) as unknown as HTMLElement,
      ),
    )!
    // The page removes the rows after the watchers of the list ran.
    scope.run(() =>
      watch(
        ids,
        (left) => {
          for (const [id, control] of controls) if (!left.includes(id)) control.remove()
        },
        { flush: 'post' },
      ),
    )
    return {
      scope,
      control: (id: string) => controls.get(id)!,
      start(id: string) {
        controls.get(id)!.focus()
        return leave(id, controls.get(id) as unknown as HTMLElement)
      },
      async show(...left: string[]) {
        ids.value = left
        await nextTick()
        await nextTick()
      },
    }
  }
  const focused = () => page.activeElement?.name

  it('skips a neighbor that left in the same refresh', async () => {
    const rows = list('a', 'b', 'c', 'd')
    rows.start('b')
    await rows.show('a', 'd')
    expect(focused()).toBe('d')
  })

  it('goes to the heading when no row of before is left', async () => {
    const rows = list('a', 'b')
    rows.start('a')
    await rows.show('new')
    expect(focused()).toBe('heading')
  })

  it('waits through a refresh that still has the row', async () => {
    const rows = list('a', 'b', 'c')
    rows.start('b')
    await rows.show('b', 'c')
    expect(focused()).toBe('b')
    await rows.show('c')
    expect(focused()).toBe('c')
  })

  it('does nothing after the person moved on, after a failure and after the page closed', async () => {
    const moved = list('a', 'b', 'c')
    moved.start('a')
    moved.control('c').focus()
    await moved.show('b', 'c')
    expect(focused()).toBe('c')

    const failed = list('a', 'b')
    failed.start('a')()
    await failed.show('b')
    expect(focused()).toBeUndefined()

    const closed = list('a', 'b')
    closed.start('a')
    const shown = closed.show('b')
    closed.scope.stop()
    await shown
    expect(focused()).not.toBe('b')
  })

  it('keeps the transfer of a newer action when an older one fails', async () => {
    const rows = list('a', 'b', 'c')
    const older = rows.start('a')
    rows.start('b')
    older()
    await rows.show('a', 'c')
    expect(focused()).toBe('c')
  })

  it('does not run the action of the next row with a key that is still held', async () => {
    const rows = list('a', 'b')
    rows.start('a')
    await rows.show('b')
    const ran = vi.fn()
    rows.control('b').addEventListener('keydown', ran)
    const press = (key: string, repeat: boolean) => {
      const event = Object.assign(new Event('keydown', { cancelable: true }), { key, repeat })
      rows.control('b').dispatchEvent(event)
      return event.defaultPrevented
    }
    expect(press('Enter', true)).toBe(true)
    expect(ran).not.toHaveBeenCalled()
    expect(press('Tab', true)).toBe(false)
    expect(press('Enter', false)).toBe(false)
    expect(ran).toHaveBeenCalledTimes(2)
  })
})
