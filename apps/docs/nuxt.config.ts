// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { dirname, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { drawerStyle } from './build/drawer-style.ts'
import { legalUrls, siteUrl } from './site.ts'

// The base path of the site, without a trailing slash. The theme writes the address of the logo as
// it finds it, so the address carries the base path. The image build sets a placeholder for it,
// which the file server replaces when it starts. The favicon link uses it too.
const basePath = (process.env.NUXT_APP_BASE_URL ?? '').replace(/\/+$/, '')

// The documentation site of windkraft. It extends the duxt layer and reads its pages from the
// docs folder at the root of the repository.
const ui = fileURLToPath(new URL('./node_modules/@ostendorf-cloud/ui/app', import.meta.url))

export default defineNuxtConfig({
  imports: { transform: { include: [/\/CustomAppVersion\.vue/] } },
  alias: { '#ui/app-version': `${ui}/app-version.ts` },
  // Let Duxt's Tailwind build scan just the version component, without loading a second theme.
  vite: {
    plugins: [
      {
        name: 'windkraft-footer',
        enforce: 'pre',
        load(id) {
          if (!id.endsWith('/app/assets/css/duxt.css')) return
          const component = relative(dirname(id), `${ui}/components/custom/CustomAppVersion.vue`)
          return `${readFileSync(id, 'utf8')}\n@source "${component}";`
        },
      },
    ],
  },

  appConfig: {
    duxt: { logo: { src: `${basePath}/wordmark.svg`, srcDark: `${basePath}/wordmark-dark.svg` } },
  },

  compatibilityDate: '2026-12-01',
  extends: ['@kirchdev/duxt', '@kirchdev/duxt-api-reference'],
  modules: ['@nuxt/eslint'],
  devtools: { enabled: false },
  telemetry: false,

  // The build draws a picture for the pages, and on a busy host one can take longer than the
  // 15 seconds the module allows.
  ogImage: { security: { renderTimeout: 120_000 } },

  // The brand tokens, loaded after the layer.
  css: ['~/assets/css/main.css'],

  devServer: {
    host: '127.0.0.1',
    port: 3100,
  },

  // The robots module answers /robots.txt at run time only. The image has no server, so the build
  // writes the file. It names the sitemap of the site. static-server compresses nothing when a
  // request arrives, so the build also writes .gz and .br files next to its text files.
  // The last two are old addresses of a guide: no page links to them, so the build is told to make
  // the pages that lead on to the new one.
  nitro: {
    compressPublicAssets: true,
    prerender: {
      // Nuxt queues four routes per CPU. On shared hosts that can exhaust the image timeout.
      concurrency: 4,
      routes: [
        '/robots.txt',
        '/guides/set-up-a-runner-host-over-ssh',
        '/de-DE/guides/set-up-a-runner-host-over-ssh',
      ],
    },
  },

  // The public settings of the page. The legal links are placeholders in the image build, and the
  // file server writes the addresses into the HTML (see app/plugins/legal-links.ts).
  runtimeConfig: { public: { version: process.env.VERSION ?? '', legal: legalUrls } },

  // The origin of the site: canonical links, hreflang, the sitemap and llms.txt need it.
  i18n: {
    defaultLocale: 'en-US',
    baseUrl: siteUrl,
    detectBrowserLanguage: { fallbackLocale: 'en-US' },
  },

  // Icons come from the bundle of the site, never from the Iconify API. The layer names the
  // icons of its own components, and this one is chosen at run time by the language menu.
  icon: {
    // Never fall back to the Iconify API: an icon that is not in the bundle stays empty.
    fallbackToApi: false,
    // The server renders the icons into the pages. The browser uses the bundle only.
    provider: { server: 'server', client: 'none' },
    clientBundle: { icons: ['lucide:globe'] },
  },

  app: {
    head: {
      // static-server hashes this inactive copy for the policy. Only the style that vaul-vue
      // inserts in the browser applies. Remove the copy when it stops inserting the style.
      style: [{ innerHTML: drawerStyle(), media: 'not all' }],
      link: [{ rel: 'icon', type: 'image/svg+xml', href: `${basePath}/favicon.svg` }],
    },
  },
})
