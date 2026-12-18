<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { Code, FileText, Mail } from '@lucide/vue'

// The licence and how to report a vulnerability.
const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section aria-labelledby="licence" class="border-t px-4 py-20 sm:px-6 sm:py-28">
    <div class="mx-auto grid max-w-6xl gap-12 lg:grid-cols-2 lg:gap-16">
      <div>
        <SectionHeading
          id="licence"
          align="start"
          :eyebrow="t('licence.eyebrow')"
          :icon="FileText"
          :title="t('licence.title')"
          :intro="t('licence.text')"
        />
        <div v-if="links.repository" :data-ss-any="links.repository" class="mt-8">
          <UiButton as-child variant="outline">
            <a :href="links.repository"><Code aria-hidden="true" />{{ t('licence.sourceLink') }}</a>
          </UiButton>
        </div>
      </div>
      <div class="flex flex-col gap-3 rounded-xl border bg-muted/40 p-6 sm:p-8">
        <h3 class="text-lg leading-snug font-semibold">{{ t('licence.reportTitle') }}</h3>
        <p class="text-muted-foreground">{{ t('licence.reportText') }}</p>
        <div>
          <UiButton as-child variant="outline" size="sm">
            <a href="mailto:security@ostendorf.cloud"><Mail aria-hidden="true" />{{ t('licence.reportLink') }}</a>
          </UiButton>
        </div>
      </div>
    </div>
  </section>
</template>
