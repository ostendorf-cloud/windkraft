// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import type { Activity } from './shared/activity'
import { defaultLocale, readSettings } from './shared/settings'

// The addresses are build-time settings, read in one place: shared/settings.ts.
const settings = readSettings(process.env)
let activity: Activity = {}
try {
  const snapshot = readFileSync(new URL('./.tmp/activity.json', import.meta.url), 'utf8')
  activity = JSON.parse(snapshot.trim() || '{}')
} catch (error) {
  if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error
}
// The landing page of windkraft. A static site: every page is rendered to HTML at build time.
export default defineNuxtConfig({
  compatibilityDate: '2026-12-01',
  devtools: { enabled: false },
  telemetry: false,

  // The landing page uses the shared site header from the UI layer.
  extends: ['@ostendorf-cloud/ui'],

  modules: ['@nuxt/eslint', '@nuxtjs/i18n'],

  // The tokens of the product, loaded after the layer. They override the defaults of the library.
  css: ['~/assets/css/landing.css'],

  typescript: { strict: true, typeCheck: false },

  devServer: { host: '127.0.0.1', port: 3200 },

  runtimeConfig: {
    public: {
      version: process.env.VERSION ?? '',
      ...settings,
      activity: {
        mergedPullRequests: activity.mergedPullRequests ?? 0,
        repositories: activity.repositories ?? 0,
      },
    },
  },

  nitro: {
    // static-server compresses nothing when a request arrives, so the build writes .gz and .br files.
    compressPublicAssets: true,
    prerender: {
      // The pages that lead to a language, the pages of each language, the two files for search
      // engines and the page for an unknown address. The links to the imprint and the privacy page
      // are settings, so the build cannot find these pages through them.
      routes: [
        '/index.html',
        '/imprint/index.html',
        '/privacy/index.html',
        '/en-US',
        '/de-DE',
        '/en-US/imprint',
        '/de-DE/imprint',
        '/en-US/privacy',
        '/de-DE/privacy',
        '/robots.txt',
        '/sitemap.xml',
        '/404.html',
      ],
      failOnError: true,
    },
  },

  app: {
    head: {
      meta: [{ name: 'viewport', content: 'width=device-width, initial-scale=1' }],
    },
  },

  i18n: {
    strategy: 'prefix',
    defaultLocale,
    baseUrl: settings.siteUrl,
    locales: [
      { code: 'en-US', language: 'en-US', name: 'English', file: 'en-US.json' },
      { code: 'de-DE', language: 'de-DE', name: 'Deutsch', file: 'de-DE.json' },
    ],
    // The path names the language. The header stores the choice in the local storage, and the page at
    // / reads it. The site sets no cookie.
    detectBrowserLanguage: false,
  },
})
