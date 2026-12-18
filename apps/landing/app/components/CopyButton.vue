<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
import { Check, Copy } from '@lucide/vue'

// Copies a text to the clipboard. The state shows for two seconds, as an icon and as a text for
// screen readers. A browser without clipboard access leaves the button without effect.
const props = defineProps<{ text: string; label: string; done: string }>()
const copied = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

async function copy() {
  try {
    await navigator.clipboard.writeText(props.text)
  } catch {
    return
  }
  copied.value = true
  clearTimeout(timer)
  timer = setTimeout(() => (copied.value = false), 2000)
}

onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <UiButton type="button" variant="ghost" size="icon" class="size-8" :aria-label="label" :title="label" @click="copy">
    <Check v-if="copied" class="text-primary" aria-hidden="true" />
    <Copy v-else aria-hidden="true" />
  </UiButton>
  <span class="sr-only" role="status">{{ copied ? done : '' }}</span>
</template>
