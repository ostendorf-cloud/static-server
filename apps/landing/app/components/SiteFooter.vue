<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { product } from '../../shared/settings'
// The shared footer of the library with the content of this site. A link shows when its address is
// set: the legal pages have no default, so a fresh installation links none.
const { t } = useI18n()
const links = useSiteLinks()

const projectLinks = computed(() => [
  ...links.value.security.map((to) => ({ to, label: t('footer.security') })),
  ...links.value.license.map((to) => ({ to, label: t('footer.licenseLink') })),
])
</script>

<template>
  <CustomSiteFooter
    :copyright="t('footer.license')"
    :repository-url="links.repository[0] ?? ''"
    :docs-url="links.docs[0] ?? ''"
    :imprint-url="links.imprint[0] ?? ''"
    :privacy-url="links.privacy[0] ?? ''"
    :repository-label="t('footer.github')"
    :docs-label="t('footer.docs')"
    :imprint-label="t('footer.imprint')"
    :privacy-label="t('footer.privacy')"
    :links="projectLinks"
    :links-label="t('footer.label')"
    :legal-label="t('footer.legalLabel')"
  >
    <span class="flex items-center gap-2 text-base font-semibold text-foreground">
      <BrandMark />
      {{ product }}
    </span>
  </CustomSiteFooter>
</template>
