<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { setup, ways } from '../../content/snippets'

// The ways to use the image, as a select with the snippet below it. The choice is shared with the
// examples further down the page. The keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const { way } = useChoice()
const labels = { image: 'install.image.label', folder: 'install.folder.label', brew: 'install.brew.label' } as const
const hints = { image: 'install.image.hint', folder: 'install.folder.hint', brew: 'install.brew.hint' } as const
</script>

<template>
  <div class="mx-auto w-full max-w-2xl text-left">
    <CodePanel
      :code="setup[way]"
      :title="t(labels[way])"
      :copy-label="t('copy.label')"
      :copied-label="t('copy.done')"
    >
      <template #bar>
        <label for="install-way" class="sr-only">{{ t('install.label') }}</label>
        <UiNativeSelect id="install-way" v-model="way">
          <option v-for="item in ways" :key="item" :value="item">{{ t(labels[item]) }}</option>
        </UiNativeSelect>
      </template>
    </CodePanel>
    <p class="mt-3 text-sm text-muted-foreground">{{ t(hints[way]) }}</p>
  </div>
</template>
