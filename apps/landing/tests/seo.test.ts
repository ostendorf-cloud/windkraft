// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { buildHead, robotsTxt, sitemapXml, structuredData } from '../shared/seo'
import { readSettings } from '../shared/settings'
import { languageStartPage } from '../shared/start'

const settings = readSettings({})
const input = { settings, locale: 'de-DE', title: 'Titel', description: 'Beschreibung' }

describe('buildHead', () => {
  it('names the canonical address of the locale', () => {
    const { link } = buildHead(input)
    expect(link).toContainEqual({ rel: 'canonical', href: 'https://windkraft.dev/de-DE' })
  })

  it('lists every language and a default as alternates', () => {
    const { link } = buildHead(input)
    expect(link.filter((item) => item.rel === 'alternate')).toEqual([
      { rel: 'alternate', hreflang: 'en-US', href: 'https://windkraft.dev/en-US' },
      { rel: 'alternate', hreflang: 'de-DE', href: 'https://windkraft.dev/de-DE' },
      { rel: 'alternate', hreflang: 'x-default', href: 'https://windkraft.dev/en-US' },
    ])
  })

  it('names the addresses of a page below the locale, which has no structured data', () => {
    const { link, script } = buildHead({ ...input, path: '/imprint' })
    expect(link.map((item) => item.href)).toEqual([
      'https://windkraft.dev/de-DE/imprint',
      'https://windkraft.dev/en-US/imprint',
      'https://windkraft.dev/de-DE/imprint',
      'https://windkraft.dev/en-US/imprint',
    ])
    expect(script).toEqual([])
  })

  it('sets the language, the title and the Open Graph tags', () => {
    const head = buildHead(input)
    expect(head.htmlAttrs).toEqual({ lang: 'de-DE' })
    expect(head.title).toBe('Titel')
    expect(head.meta).toContainEqual({ name: 'description', content: 'Beschreibung' })
    expect(head.meta).toContainEqual({ property: 'og:locale', content: 'de_DE' })
    expect(head.meta).toContainEqual({ property: 'og:locale:alternate', content: 'en_US' })
    expect(head.meta).toContainEqual({ property: 'og:site_name', content: 'Windkraft' })
    expect(head.meta).toContainEqual({ property: 'og:url', content: 'https://windkraft.dev/de-DE' })
  })

  it('adds the picture of the preview only when there is one', () => {
    expect(buildHead(input).meta.some((item) => 'property' in item && item.property === 'og:image')).toBe(
      false,
    )
    const withImage = buildHead({
      ...input,
      image: { url: 'https://windkraft.dev/a.webp', width: 1280, height: 800, alt: 'Alt' },
    })
    expect(withImage.meta).toContainEqual({ property: 'og:image', content: 'https://windkraft.dev/a.webp' })
    expect(withImage.meta).toContainEqual({ name: 'twitter:card', content: 'summary_large_image' })
  })
})

describe('structured data', () => {
  const image = { url: 'https://windkraft.dev/og/og-de-DE.png', width: 1200, height: 630, alt: 'Alt' }

  it('is one data block with the site and the software, with absolute addresses', () => {
    const { script } = buildHead({ ...input, image })
    expect(script).toHaveLength(1)
    expect(script[0]!.type).toBe('application/ld+json')
    const data = JSON.parse(script[0]!.innerHTML)
    expect(data['@context']).toBe('https://schema.org')
    const [site, software] = data['@graph']
    expect(site).toMatchObject({
      '@type': 'WebSite',
      name: 'Windkraft',
      url: 'https://windkraft.dev/de-DE',
      inLanguage: 'de-DE',
    })
    expect(software).toMatchObject({
      '@type': 'SoftwareApplication',
      name: 'Windkraft',
      description: 'Beschreibung',
      url: 'https://windkraft.dev/de-DE',
      image: image.url,
    })
  })

  it('has one identifier for each language, so two languages are no one entity with two addresses', () => {
    const ids = (locale: string) =>
      (JSON.parse(structuredData({ ...input, locale }))['@graph'] as { '@id': string; url: string }[]).map(
        (item) => [item['@id'], item.url],
      )
    const [english, german] = [ids('en-US'), ids('de-DE')]
    for (const [index, [id, url]] of english.entries()) {
      expect(id).toContain(url)
      expect(german[index]![0]).not.toBe(id)
    }
  })

  it('names no organization and no rating', () => {
    expect(structuredData(input)).not.toMatch(/Organization|aggregateRating|review/)
  })

  it('follows the base path of the site', () => {
    const below = readSettings({ WINDKRAFT_LANDING_URL: 'https://example.com/site' })
    expect(structuredData({ ...input, settings: below })).toContain('"url":"https://example.com/site/de-DE"')
  })

  it('cannot end the script element', () => {
    const text = structuredData({ ...input, description: 'a </script><b>' })
    expect(text).not.toContain('<')
    expect(JSON.parse(text)['@graph'][1].description).toBe('a </script><b>')
  })
})

describe('robotsTxt and sitemapXml', () => {
  it('points robots.txt to the sitemap of the site', () => {
    expect(robotsTxt(settings)).toContain('Sitemap: https://windkraft.dev/sitemap.xml')
  })

  it('disallows nothing, so the noindex of the app is seen, and names the documentation sitemap when set', () => {
    expect(robotsTxt(settings)).not.toContain('Disallow')
    expect(robotsTxt(settings)).not.toContain('docs')
    const shared = readSettings({ WINDKRAFT_DOCS_SITEMAP: 'https://docs.windkraft.dev/sitemap_index.xml' })
    const text = robotsTxt(shared)
    expect(text).not.toContain('Disallow')
    expect(text).toContain('Sitemap: https://docs.windkraft.dev/sitemap_index.xml\n')
  })

  it('lists each page once with the alternates', () => {
    const xml = sitemapXml(settings)
    expect([...xml.matchAll(/<loc>([^<]+)<\/loc>/g)].map((match) => match[1])).toEqual(
      ['', '/imprint', '/privacy'].flatMap((path) => [
        `https://windkraft.dev/en-US${path}`,
        `https://windkraft.dev/de-DE${path}`,
      ]),
    )
    expect(xml).toContain('hreflang="x-default" href="https://windkraft.dev/en-US"')
  })

  it('follows another address of the site', () => {
    const other = readSettings({ WINDKRAFT_LANDING_URL: 'https://example.com' })
    expect(sitemapXml(other)).toContain('<loc>https://example.com/en-US</loc>')
  })
})

describe('languageStartPage', () => {
  it('links both languages below the base path and is not indexed', () => {
    const below = readSettings({ WINDKRAFT_LANDING_BASE: '/site' })
    for (const path of ['', '/imprint']) {
      const page = languageStartPage(below, 'Windkraft', path)
      expect(page).toContain(`href="/site/en-US${path}"`)
      expect(page).toContain(`href="/site/de-DE${path}"`)
      expect(page).toContain('noindex')
    }
  })
})
