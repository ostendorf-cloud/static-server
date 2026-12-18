<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
// A block of code with a title bar and a copy button. The title and the labels come from the caller.
// The slot in the bar holds a control of the caller, for example a select.
defineProps<{ code: string; title?: string; copyLabel: string; copiedLabel: string }>()
</script>

<template>
  <div class="min-w-0 overflow-hidden rounded-xl border bg-card shadow-sm">
    <div class="flex min-h-12 items-center justify-between gap-3 border-b bg-muted/60 px-3 py-1.5">
      <div class="flex min-w-0 items-center gap-3">
        <slot name="bar">
          <span v-if="title" class="min-w-0 pl-1 font-mono text-xs text-muted-foreground [overflow-wrap:anywhere]">{{ title }}</span>
        </slot>
      </div>
      <CopyButton :text="code" :label="copyLabel" :done="copiedLabel" />
    </div>
    <pre
      class="p-4 font-mono text-xs leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere] sm:p-5 sm:text-sm"
      tabindex="0"
      :aria-label="title"
    >{{ code }}</pre>
  </div>
</template>
