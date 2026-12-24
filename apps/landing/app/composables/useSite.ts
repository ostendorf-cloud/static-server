// SPDX-License-Identifier: Apache-2.0

import { docsLink, type Settings } from '../../shared/settings'

// The settings of the build: shared/settings.ts. They are written into every page. The file server
// writes the real addresses into the page when it starts, so the page a browser or a crawler gets
// is complete and the page the browser renders agrees with it.
export function useSiteSettings(): Settings {
  return useRuntimeConfig().public as unknown as Settings
}

// A link is a list: its address, or nothing when the address is not set. Render it with `v-for` on
// the outermost element that goes with it, never with `v-if`. The file server removes that element
// from the HTML when the address is empty. An empty `v-for` matches what is left, because its two
// comments stay. An empty `v-if` expects a comment that is not there, and the hydration breaks.
export function useSiteLinks() {
  const settings = useSiteSettings()
  const { locale } = useI18n()
  const list = (address: string | null) => (address ? [address] : [])
  return computed(() => ({
    docs: list(docsLink(settings, locale.value)),
    start: list(docsLink(settings, locale.value, '/getting-started')),
    first: list(docsLink(settings, locale.value, '/getting-started/first-site')),
    compare: list(docsLink(settings, locale.value, '/getting-started/compare-with-other-servers')),
    security: list(docsLink(settings, locale.value, '/concepts/security-model')),
    repository: list(settings.repositoryUrl),
    license: list(settings.repositoryUrl && `${settings.repositoryUrl}/blob/main/LICENSE`),
    // The legal pages have no default: no address, no link.
    imprint: list(settings.imprintUrl),
    privacy: list(settings.privacyUrl),
  }))
}
