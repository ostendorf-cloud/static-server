<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { product } from '../../shared/settings'
import { FileText, Mail } from '@lucide/vue'

// The license and how to report a vulnerability.
const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section aria-labelledby="license" class="band px-4 py-20 sm:px-6 sm:py-28">
    <div class="mx-auto grid max-w-6xl gap-12 lg:grid-cols-2 lg:gap-16">
      <div>
        <SectionHeading
          id="license"
          align="start"
          :eyebrow="t('license.eyebrow')"
          :icon="FileText"
          :title="t('license.title')"
          :intro="t('license.text', { product })"
        />
        <div v-for="href in links.repository" :key="href" :data-ss-any="href" class="mt-8">
          <UiButton as-child variant="outline">
            <a :href="href"><GithubMark />{{ t('license.sourceLink') }}</a>
          </UiButton>
        </div>
      </div>
      <div class="flex flex-col gap-3 rounded-xl border bg-muted/40 p-6 sm:p-8">
        <h3 class="text-lg leading-snug font-semibold">{{ t('license.reportTitle') }}</h3>
        <p class="text-muted-foreground">{{ t('license.reportText') }}</p>
        <div>
          <UiButton as-child variant="outline" size="sm">
            <a href="mailto:security@ostendorf.cloud"><Mail aria-hidden="true" />{{ t('license.reportLink') }}</a>
          </UiButton>
        </div>
      </div>
    </div>
  </section>
</template>
