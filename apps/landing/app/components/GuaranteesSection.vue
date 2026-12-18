<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { ArrowRight, Ban, FileCheck, Gauge, Layers, LockKeyhole, PackageMinus, ShieldCheck, Wifi } from '@lucide/vue'

// What the server guarantees, in plain words. The documentation has the table with the tests. The
// keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const links = useSiteLinks()
const items = [
  { icon: PackageMinus, title: 'guarantees.image.title', text: 'guarantees.image.text' },
  { icon: LockKeyhole, title: 'guarantees.readonly.title', text: 'guarantees.readonly.text' },
  { icon: Wifi, title: 'guarantees.offline.title', text: 'guarantees.offline.text' },
  { icon: Ban, title: 'guarantees.files.title', text: 'guarantees.files.text' },
  { icon: ShieldCheck, title: 'guarantees.policy.title', text: 'guarantees.policy.text' },
  { icon: FileCheck, title: 'guarantees.values.title', text: 'guarantees.values.text' },
  { icon: Layers, title: 'guarantees.placeholders.title', text: 'guarantees.placeholders.text' },
  { icon: Gauge, title: 'guarantees.limits.title', text: 'guarantees.limits.text' },
]
</script>

<template>
  <section aria-labelledby="guarantees" class="border-t px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="guarantees"
      :eyebrow="t('guarantees.eyebrow')"
      :icon="ShieldCheck"
      :title="t('guarantees.title')"
      :intro="t('guarantees.intro')"
    />
    <ul class="mx-auto mt-14 grid max-w-6xl gap-6 sm:grid-cols-2 lg:grid-cols-4">
      <li v-for="item in items" :key="item.title">
        <UiCard class="h-full gap-4 shadow-none">
          <UiCardHeader class="gap-4">
            <span class="flex size-10 items-center justify-center rounded-md bg-muted text-primary">
              <component :is="item.icon" class="size-5" aria-hidden="true" />
            </span>
            <UiCardTitle class="text-lg leading-snug">{{ t(item.title) }}</UiCardTitle>
          </UiCardHeader>
          <UiCardContent class="text-muted-foreground">{{ t(item.text) }}</UiCardContent>
        </UiCard>
      </li>
    </ul>
    <div v-if="links.security" :data-ss-any="links.security" class="mt-10 text-center">
      <UiButton as-child variant="outline" size="sm">
        <a :href="links.security">{{ t('guarantees.link') }}<ArrowRight aria-hidden="true" /></a>
      </UiButton>
    </div>
  </section>
</template>
