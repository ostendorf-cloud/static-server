// SPDX-License-Identifier: Apache-2.0

import { variants, ways, type Variant, type Way } from '../../content/snippets'

// The two choices of the page: how to use the image, and what kind of site it serves. The prerendered
// page shows the first of each. In the browser the stored choice replaces it, and every example of
// the page follows the choice. Storage can be blocked, so every access is guarded.
const wayKey = 'static_server_way'
const variantKey = 'static_server_variant'

function read<T extends string>(key: string, allowed: readonly T[]): T | null {
  try {
    const stored = window.localStorage.getItem(key)
    return allowed.find((value) => value === stored) ?? null
  } catch {
    return null
  }
}

function write(key: string, value: string) {
  try {
    window.localStorage.setItem(key, value)
  } catch {
    // Without storage the choice lasts until the page closes.
  }
}

export function useChoice() {
  const way = useState<Way>('choice-way', () => ways[0]!)
  const variant = useState<Variant>('choice-variant', () => variants[0]!)
  return { way, variant }
}

/** Called once, by the page: restores the stored choice in the browser and stores each change. */
export function useStoredChoice() {
  const { way, variant } = useChoice()
  onMounted(() => {
    way.value = read(wayKey, ways) ?? way.value
    variant.value = read(variantKey, variants) ?? variant.value
    watch(way, (value) => write(wayKey, value))
    watch(variant, (value) => write(variantKey, value))
  })
}
