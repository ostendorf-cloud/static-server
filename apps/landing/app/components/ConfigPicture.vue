<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import manifest from '../../content/manifest.yaml?raw'
import startOutput from '../../content/start-output.txt?raw'

// The picture of the product: the manifest of the example site and what the server prints when it
// checks and starts that site. Both come from files that the repository checks against the real
// example (tests/content.test.ts and tests/test_start_output.py), so nothing on the page is invented.
const { t } = useI18n()
</script>

<template>
  <WindowFrame :title="t('hero.windowTitle')">
    <div class="grid divide-y lg:grid-cols-2 lg:divide-x lg:divide-y-0">
      <figure class="min-w-0">
        <figcaption class="border-b px-4 py-2 font-mono text-xs text-muted-foreground">
          {{ t('hero.manifestTitle') }}
        </figcaption>
        <pre
          class="p-4 font-mono text-xs leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere] sm:p-6 sm:text-sm"
          tabindex="0"
          :aria-label="t('hero.manifestTitle')"
        >{{ manifest }}</pre>
      </figure>
      <figure class="min-w-0">
        <figcaption class="border-b px-4 py-2 font-mono text-xs text-muted-foreground">
          {{ t('hero.terminalTitle') }}
        </figcaption>
        <pre
          class="p-4 font-mono text-xs leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere] sm:p-6"
          tabindex="0"
          :aria-label="t('hero.terminalTitle')"
        >{{ startOutput }}</pre>
      </figure>
    </div>
  </WindowFrame>
</template>
