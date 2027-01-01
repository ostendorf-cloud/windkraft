// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { browserStorage, privacySections } from '../app/legal/text'

// The German text is the binding one, so the English one has to say the same: the same sections and
// paragraphs with the same names of cookies and of what the browser stores.
const names = (paragraphs: readonly string[]) =>
  paragraphs.map((text) => [...text.matchAll(/[„"]([a-z][\w:-]*)[“"]/g)].map((match) => match[1]).sort())
const german = privacySections['de-DE']
const english = privacySections['en-US']

describe('the own text of the privacy page', () => {
  it('has the same sections, paragraphs and names in both languages', () => {
    expect(english.map((section) => section.id)).toEqual(german.map((section) => section.id))
    for (const [index, section] of german.entries()) {
      expect(names(english[index]!.paragraphs), section.id).toEqual(names(section.paragraphs))
    }
    expect(names(browserStorage['en-US'])).toEqual(names(browserStorage['de-DE']))
  })

  it('names what the landing page and the documentation store', () => {
    const all = [...german.flatMap((section) => section.paragraphs), ...browserStorage['de-DE']]
    expect(names(all).flat().sort()).toEqual([
      'content_',
      'duxt-request-body-view',
      'duxt-request-sample',
      'duxt:announcements',
      'duxt:recent-pages',
      'duxt_locale',
      'nuxt-color-mode',
      'windkraft_install_way',
      'windkraft_values_variant',
    ])
  })

  it('names no hosting provider', () => {
    expect(JSON.stringify([privacySections, browserStorage])).not.toMatch(/Hetzner|Cloudflare|Oracle/)
  })
})
