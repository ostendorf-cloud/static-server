<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { product } from '../../shared/settings'
import { ArrowRight, Scale } from '@lucide/vue'

// A short pointer. The comparison itself, with a source for every cell, is a page of the
// documentation, so it has one home. The link comes from the run-time address of the docs.
const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section id="compare" aria-labelledby="compare-title" class="px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="compare-title"
      :eyebrow="t('compare.eyebrow')"
      :icon="Scale"
      :title="t('compare.title', { product })"
      :intro="t('compare.text', { product })"
    />
    <div v-for="href in links.compare" :key="href" :data-ss-any="href" class="mt-10 text-center">
      <UiButton as-child>
        <a :href="href">{{ t('compare.link') }}<ArrowRight aria-hidden="true" /></a>
      </UiButton>
    </div>
  </section>
</template>
