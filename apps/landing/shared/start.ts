// SPDX-License-Identifier: Elastic-2.0

import { startPage } from '#ui/start-page'
import { defaultLocale, type Settings } from './settings'

// The pages at an address without a language: / and the addresses of the imprint and the privacy
// page. Every page of the site lives under a locale, so these only send a visitor on. The UI
// library writes them.

const languages = [
  { code: 'en-US', name: 'English' },
  { code: 'de-DE', name: 'Deutsch' },
] as const

export function languageStartPage(settings: Settings, title: string, path = ''): string {
  return startPage({
    locales: languages,
    defaultLocale,
    title,
    path,
    base: settings.basePath,
    // The address of the site holds the base path already.
    siteUrl: settings.siteUrl,
    icon: `${settings.basePath}/favicon.svg`,
  })
}
