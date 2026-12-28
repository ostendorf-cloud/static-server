// SPDX-License-Identifier: Apache-2.0

import comparison from '../data/compare.json'

const product = comparison.tools.find(({ id }) => id === 'static-server')
if (!product) throw new Error('Missing static-server comparison entry')

// Everything the theme shows is data. The pages come from the docs folder at the root of the
// repository, German pages from docs/de. The files of the logo are set in nuxt.config.ts, because
// their address carries the base path of the site.
export default defineAppConfig({
  duxt: {
    title: product.name,
    organization: { name: product.name },
    logo: { alt: product.name },
    locales: ['en-US', 'de-DE'],
    sourceOptions: { defaultLocale: 'en-US' },
    sources: [
      {
        path: 'docs',
        locales: ['en-US', { locale: 'de-DE', path: 'docs/de' }],
        // The build reads no git history, so a build in a container and one in a checkout agree.
        history: false,
      },
    ],
    sections: [
      {
        label: { 'en-US': 'Getting started', 'de-DE': 'Erste Schritte' },
        to: '/getting-started',
        icon: 'lucide:rocket',
      },
      { label: { 'en-US': 'Guides', 'de-DE': 'Anleitungen' }, to: '/guides', icon: 'lucide:book-open' },
      { label: { 'en-US': 'Concepts', 'de-DE': 'Konzepte' }, to: '/concepts', icon: 'lucide:lightbulb' },
      { label: { 'en-US': 'Reference', 'de-DE': 'Referenz' }, to: '/reference', icon: 'lucide:list' },
      { label: { 'en-US': 'Operations', 'de-DE': 'Betrieb' }, to: '/operations', icon: 'lucide:wrench' },
    ],
    navigation: [
      {
        label: { 'en-US': 'Docs', 'de-DE': 'Doku' },
        to: '/getting-started',
        icon: 'lucide:book-open-text',
      },
    ],
    // No tracking: the page feedback row needs a collector, so it is off.
    feedback: false,
  },
})
