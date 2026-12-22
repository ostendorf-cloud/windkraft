// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { documentTitle, instanceClass, instanceClasses } from '../app/utils/instance'
import { contrast, hexToRgb } from '../app/utils/terminal-palette'

const css = readFileSync(new URL('../app/assets/css/app.css', import.meta.url), 'utf8')
const token = (name: string) => new RegExp(`--${name}:\\s*(#[0-9a-fA-F]{6});`).exec(css)![1]!

describe('the title of the tab', () => {
  it('puts the label first', () => {
    expect(documentTitle('Inbox', 'windkraft', 'stage')).toBe('stage · Inbox - windkraft')
    expect(documentTitle(undefined, 'windkraft', 'stage')).toBe('stage · windkraft')
  })

  it('is unchanged without a label', () => {
    expect(documentTitle('Inbox', 'windkraft', null)).toBe('Inbox - windkraft')
    expect(documentTitle(undefined, 'windkraft', undefined)).toBe('windkraft')
  })
})

describe('the colors of the badge', () => {
  it.each(Object.entries(instanceClasses))('%s is readable: 4.5:1 with its ink', (color, classes) => {
    expect(classes).toContain(`bg-(--instance-${color})`)
    const ink = /text-\(--(instance-ink-\w+)\)/.exec(classes)![1]!
    expect(contrast(hexToRgb(token(ink)), hexToRgb(token(`instance-${color}`)))).toBeGreaterThanOrEqual(4.5)
  })

  it('takes gray for a color it does not know', () => {
    expect(instanceClass('pink')).toBe(instanceClasses.gray)
  })
})
