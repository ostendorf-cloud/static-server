// SPDX-License-Identifier: Apache-2.0

import { defaultLocale, readSettings } from './shared/settings'

// The addresses are build-time settings, read in one place: shared/settings.ts.
const settings = readSettings(process.env)
// The landing page of static-server. A static site: every page is rendered to HTML at build time.
export default defineNuxtConfig({
  compatibilityDate: '2026-12-01',
  devtools: { enabled: false },
  telemetry: false,

  // The shared UI library, the same version as the web app.
  extends: ['@ostendorf-cloud/ui'],

  modules: ['@nuxt/eslint', '@nuxtjs/i18n'],

  // The tokens of the product, loaded after the layer. They override the defaults of the library.
  css: ['~/assets/css/landing.css'],

  typescript: { strict: true, typeCheck: false },

  devServer: { host: '127.0.0.1', port: 3200 },

  runtimeConfig: { public: { ...settings } },

  nitro: {
    prerender: {
      // The pages at the addresses without a language, the pages of the languages, the two files for
      // search engines and the page for an unknown address. The build does not find the legal pages
      // through their links, because the footer links are placeholders.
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
    // The module would keep the language in a cookie. The shared start page and header of the
    // library keep it in the local storage, only after a choice.
    detectBrowserLanguage: false,
  },
})
