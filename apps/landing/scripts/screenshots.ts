// SPDX-License-Identifier: Apache-2.0

// `task landing:screenshots`: takes screenshots of the landing page for review, in both languages,
// in light and in dark, at 1440 and at 360 pixels wide. It does not change the repository.
//
// Usage: node scripts/screenshots.ts <site url> <output folder>
import { mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from '@playwright/test'

const [siteUrl, outDir] = process.argv.slice(2)
if (!siteUrl || !outDir) {
  console.error('usage: node scripts/screenshots.ts <site url> <output folder>')
  process.exit(2)
}

const locales = ['en-US', 'de-DE']
const schemes = ['light', 'dark'] as const
const widths = [1440, 360]

await mkdir(outDir, { recursive: true })
const browser = await chromium.launch()
try {
  for (const locale of locales) {
    for (const scheme of schemes) {
      for (const width of widths) {
        const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: scheme })
        const page = await context.newPage()
        await page.goto(new URL(`/${locale}`, siteUrl).href, { waitUntil: 'networkidle' })
        const file = join(outDir, `landing-${locale}-${scheme}-${width}.png`)
        await page.screenshot({ path: file, fullPage: true })
        console.log(`screenshots: ${file}`)
        await context.close()
      }
    }
  }
} finally {
  await browser.close()
}
