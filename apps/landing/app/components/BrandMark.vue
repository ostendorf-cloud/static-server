<!-- SPDX-License-Identifier: Apache-2.0 -->
<script setup lang="ts">
// The mark of the product: a rack with two units. The top one is the outline of a site, the bottom
// one is solid and carries the light that says it is serving. The same drawing as the icon of the
// site, which has its own light and dark variant.
</script>

<template>
  <svg
    viewBox="0 0 32 32"
    class="size-6 shrink-0 text-primary"
    fill="none"
    stroke="currentColor"
    stroke-width="2.4"
    aria-hidden="true"
    focusable="false"
  >
    <rect x="5" y="6" width="22" height="8" rx="2.4" />
    <rect x="5" y="18" width="22" height="8" rx="2.4" fill="currentColor" />
    <circle cx="10.5" cy="10" r="1.3" fill="currentColor" stroke="none" />
    <circle cx="10.5" cy="22" r="1.3" class="fill-background" stroke="none" />
  </svg>
</template>
