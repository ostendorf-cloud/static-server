<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { ArrowRight, Boxes } from '@lucide/vue'

// The three lines of a site image. They are the lines of the guide in the documentation.
const { t } = useI18n()
const links = useSiteLinks()
const containerfile =
  'FROM ghcr.io/ostendorf-cloud/static-server:<version>@sha256:<digest>\n' +
  'COPY public /public\n' +
  'COPY static-server.yaml /static-server.yaml'
</script>

<template>
  <section aria-labelledby="use" class="border-t bg-muted/40 px-4 py-20 sm:px-6 sm:py-28">
    <div class="mx-auto grid max-w-6xl items-center gap-12 lg:grid-cols-2 lg:gap-16">
      <div>
        <SectionHeading
          id="use"
          align="start"
          :eyebrow="t('use.eyebrow')"
          :icon="Boxes"
          :title="t('use.title')"
          :intro="t('use.intro')"
        />
        <div v-if="links.first" :data-ss-any="links.first" class="mt-8">
          <UiButton as-child variant="outline">
            <a :href="links.first">{{ t('use.link') }}<ArrowRight aria-hidden="true" /></a>
          </UiButton>
        </div>
      </div>
      <WindowFrame :title="t('use.windowTitle')">
        <pre
          class="p-4 font-mono text-sm leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere] sm:p-6"
          tabindex="0"
          :aria-label="t('use.windowTitle')"
        >{{ containerfile }}</pre>
      </WindowFrame>
    </div>
  </section>
</template>
