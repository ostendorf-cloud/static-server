<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { ArrowRight, Boxes } from '@lucide/vue'
import { manifests, start, variants, type Variant } from '../../content/snippets'

// One example in two variants: a prerendered site and a single page app. The variant and the way
// of the hero decide what the two blocks show. The keys are written out, so the check for unused
// keys sees them.
const { t } = useI18n()
const links = useSiteLinks()
const { way, variant } = useChoice()
const variantLabels = { site: 'use.site.label', spa: 'use.spa.label' } as const
const variantTexts = { site: 'use.site.text', spa: 'use.spa.text' } as const
const startTitles = { image: 'use.startImage', folder: 'use.startFolder', brew: 'use.startBrew' } as const
const pick = (value: unknown) => (variants as readonly string[]).includes(value as string)
</script>

<template>
  <section id="use" aria-labelledby="use-title" class="band px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="use-title"
      :eyebrow="t('use.eyebrow')"
      :icon="Boxes"
      :title="t('use.title')"
      :intro="t('use.intro')"
    />
    <UiTabs
      class="mx-auto mt-12 max-w-6xl gap-6"
      :model-value="variant"
      @update:model-value="(value) => pick(value) && (variant = value as Variant)"
    >
      <UiTabsList class="mx-auto h-auto max-w-full" :aria-label="t('use.variantLabel')">
        <UiTabsTrigger v-for="item in variants" :key="item" :value="item" class="px-3 py-1.5 whitespace-normal sm:px-4">
          {{ t(variantLabels[item]) }}
        </UiTabsTrigger>
      </UiTabsList>
      <p class="mx-auto max-w-2xl text-center text-muted-foreground">{{ t(variantTexts[variant]) }}</p>
      <div class="mt-4 grid gap-6 lg:grid-cols-2">
        <CodePanel
          :code="manifests[variant]"
          :title="t('hero.manifestTitle')"
          :copy-label="t('copy.label')"
          :copied-label="t('copy.done')"
        />
        <CodePanel
          :code="start[way][variant]"
          :title="t(startTitles[way])"
          :copy-label="t('copy.label')"
          :copied-label="t('copy.done')"
        />
      </div>
    </UiTabs>
    <div v-for="href in links.first" :key="href" :data-ss-any="href" class="mt-10 text-center">
      <UiButton as-child variant="outline">
        <a :href="href">{{ t('use.link') }}<ArrowRight aria-hidden="true" /></a>
      </UiButton>
    </div>
  </section>
</template>
