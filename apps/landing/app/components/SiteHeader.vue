<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { product } from '../../shared/settings'
import { BookOpenText } from '@lucide/vue'

// The shared header of the library with the content of this site: the mark and the name, the
// documentation as a text link and the repository as an icon link.
const { t, locale, locales, setLocale } = useI18n()
const localePath = useLocalePath()
const links = useSiteLinks()

const languages = computed(() =>
  locales.value.map((item) => ({ code: item.code, name: item.name ?? item.code })),
)
const choice = computed({
  get: () => locale.value as string,
  set: (code: string) => void setLocale(code as typeof locale.value),
})
const languageLabel = computed(() =>
  t('preferences.languageCurrent', {
    name: languages.value.find((item) => item.code === locale.value)?.name ?? locale.value,
  }),
)
</script>

<template>
  <!-- The server removes a link whose address is empty. So the documentation link is no `links`
       entry, and each slot holds an element around its link: Vue renders a slot with only an empty
       list in another shape than the server leaves, and the page would not hydrate. -->
  <CustomSiteHeader
    v-model="choice"
    :home-to="localePath('/')"
    :home-label="t('nav.home', { product })"
    :nav-label="t('nav.label')"
    :locales="languages"
    :language-label="languageLabel"
    :theme-label="t('preferences.theme')"
    :light-label="t('theme.light')"
    :dark-label="t('theme.dark')"
    :system-label="t('theme.system')"
  >
    <template #logo>
      <span class="flex items-center gap-2">
        <BrandMark />
        {{ product }}
      </span>
    </template>
    <div class="contents">
      <UiButton v-for="href in links.docs" :key="href" as-child variant="ghost" size="sm">
        <a :href="href"><BookOpenText aria-hidden="true" />{{ t('nav.docs') }}</a>
      </UiButton>
    </div>
    <template #controls>
      <div class="contents">
        <UiButton v-for="href in links.repository" :key="href" as-child variant="ghost" size="icon">
          <a :href="href" :aria-label="t('nav.repository')" :title="t('nav.repository')">
            <GithubMark />
          </a>
        </UiButton>
      </div>
    </template>
  </CustomSiteHeader>
</template>
