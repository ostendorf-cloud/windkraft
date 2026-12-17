import tailwindcss from '@tailwindcss/vite'

export default defineNuxtConfig({
  compatibilityDate: '2026-12-01',
  ssr: false,
  devtools: { enabled: false },
  telemetry: false,

  modules: ['@nuxt/eslint', '@nuxtjs/i18n', '@nuxtjs/color-mode', '@pinia/nuxt', '@nuxt/icon'],

  css: ['~/assets/css/tokens.css', '~/assets/css/main.css'],

  vite: {
    plugins: [tailwindcss()],
  },

  typescript: {
    strict: true,
    typeCheck: false,
  },

  devServer: {
    host: '127.0.0.1',
    port: 3000,
  },

  // The API address is not part of the build. The app loads /config.json at start.
  app: {
    head: {
      htmlAttrs: { lang: 'en-US' },
      meta: [{ name: 'viewport', content: 'width=device-width, initial-scale=1' }],
    },
  },

  i18n: {
    strategy: 'prefix',
    defaultLocale: 'en-US',
    locales: [
      { code: 'en-US', language: 'en-US', name: 'English', file: 'en-US.json' },
      { code: 'de-DE', language: 'de-DE', name: 'Deutsch', file: 'de-DE.json' },
    ],
    // First visit: the path, then the stored choice, then the browser, then the default.
    detectBrowserLanguage: {
      useCookie: true,
      cookieKey: 'windkraft_locale',
      // Secure outside development. The development server runs on plain http.
      cookieSecure: !import.meta.dev,
      redirectOn: 'root',
      alwaysRedirect: false,
      fallbackLocale: 'en-US',
    },
  },

  colorMode: {
    preference: 'system',
    fallback: 'light',
    storageKey: 'windkraft-color-mode',
    classSuffix: '',
  },

  icon: {
    // Icons are bundled with the app. No request to an icon service.
    provider: 'none',
    clientBundle: {
      scan: true,
      sizeLimitKb: 256,
      // Icons named in data, not in a template, are listed here.
      icons: [
        'lucide:inbox',
        'lucide:list-checks',
        'lucide:columns-3',
        'lucide:terminal',
        'lucide:folder',
        'lucide:workflow',
        'lucide:server',
      ],
    },
    mode: 'svg',
  },
})
