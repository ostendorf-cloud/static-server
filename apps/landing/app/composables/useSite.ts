// SPDX-License-Identifier: Apache-2.0

import { docsLink, type Settings } from '../../shared/settings'

// The settings of the build: shared/settings.ts. They are written into every page. The file server
// writes the real addresses into the page when it starts, so the page a browser or a crawler gets
// is complete and the page the browser renders agrees with it.
export function useSiteSettings(): Settings {
  return useRuntimeConfig().public as unknown as Settings
}

// A link is null when its address is not set. The component then renders nothing: the file server
// leaves no element in the HTML for it either.
export function useSiteLinks() {
  const settings = useSiteSettings()
  const { locale } = useI18n()
  return computed(() => {
    const repository = settings.repositoryUrl || null
    return {
      docs: docsLink(settings, locale.value),
      start: docsLink(settings, locale.value, '/getting-started'),
      first: docsLink(settings, locale.value, '/getting-started/first-site'),
      compare: docsLink(settings, locale.value, '/getting-started/compare-with-other-servers'),
      security: docsLink(settings, locale.value, '/concepts/security-model'),
      repository,
      license: repository ? `${repository}/blob/main/LICENSE` : null,
      // The legal pages have no default: no address, no link.
      imprint: settings.imprintUrl || null,
      privacy: settings.privacyUrl || null,
    }
  })
}
