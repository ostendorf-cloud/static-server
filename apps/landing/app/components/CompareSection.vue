<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { Scale } from '@lucide/vue'

// An honest comparison. Every statement about another server comes from its own documentation,
// which is linked. The keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const others = [
  { name: 'compare.swsName', text: 'compare.swsText', href: 'https://static-web-server.net/' },
  {
    name: 'compare.caddyName',
    text: 'compare.caddyText',
    href: 'https://caddyserver.com/docs/caddyfile/directives/file_server',
  },
  {
    name: 'compare.nginxName',
    text: 'compare.nginxText',
    href: 'https://github.com/nginxinc/docker-nginx-unprivileged',
  },
  { name: 'compare.gostaticName', text: 'compare.gostaticText', href: 'https://github.com/PierreZ/goStatic' },
  { name: 'compare.darkhttpdName', text: 'compare.darkhttpdText', href: 'https://unix4lyfe.org/darkhttpd/' },
]
const linkClass =
  'rounded-sm underline underline-offset-4 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none'
</script>

<template>
  <section aria-labelledby="compare" class="border-t px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="compare"
      :eyebrow="t('compare.eyebrow')"
      :icon="Scale"
      :title="t('compare.title')"
      :intro="t('compare.intro')"
    />
    <div class="mx-auto mt-14 grid max-w-6xl gap-10 lg:grid-cols-2 lg:gap-16">
      <ul class="flex flex-col gap-5">
        <li v-for="other in others" :key="other.name" class="flex flex-col gap-1">
          <h3 class="leading-snug font-semibold">
            <a :class="linkClass" :href="other.href" target="_blank" rel="noopener noreferrer"
              >{{ t(other.name) }}<span class="sr-only"> {{ t('footer.newTab') }}</span></a
            >
          </h3>
          <p class="text-muted-foreground">{{ t(other.text) }}</p>
        </li>
      </ul>
      <div class="flex flex-col gap-6 rounded-xl border bg-muted/40 p-6 sm:p-8">
        <div>
          <h3 class="text-lg leading-snug font-semibold">{{ t('compare.ownTitle') }}</h3>
          <p class="mt-2 text-muted-foreground">{{ t('compare.ownText') }}</p>
        </div>
        <div>
          <h3 class="text-lg leading-snug font-semibold">{{ t('compare.notTitle') }}</h3>
          <p class="mt-2 text-muted-foreground">{{ t('compare.notText') }}</p>
        </div>
      </div>
    </div>
  </section>
</template>
