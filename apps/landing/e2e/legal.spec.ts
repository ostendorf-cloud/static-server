// SPDX-License-Identifier: Apache-2.0

import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { siteStorage } from '../app/legal/text'
import { expectSiteCopy } from './copy'
import { watch } from './watch'

// The server of this suite has an invented operator and the settings for a rented server,
// Cloudflare and an own mail server.
const locales = ['en-US', 'de-DE'] as const
const titles = {
  'en-US': { imprint: 'Imprint', privacy: 'Privacy policy' },
  'de-DE': { imprint: 'Impressum', privacy: 'Datenschutzerklärung' },
}
const blocks = {
  'en-US': ['Hosting on a rented server', 'Delivery through Cloudflare', 'Server log files'],
  'de-DE': ['Hosting auf einem gemieteten Server', 'Auslieferung über Cloudflare', 'Server-Log-Dateien'],
}
/** The address of a page. The server adds a slash to the address of a folder. */
const address = (locale: string, path: string) => new RegExp(`/${locale}${path}/?$`)
const disputeResolution = { 'en-US': 'dispute resolution proceedings', 'de-DE': 'Streitbeilegungsverfahren' }
const cloudflareContract = {
  'en-US': 'A data processing agreement is in place with Cloudflare. Cloudflare is certified under the EU-US Data Privacy Framework.',
  'de-DE': 'Mit Cloudflare besteht ein Vertrag über Auftragsverarbeitung. Cloudflare ist nach dem EU-US Data Privacy Framework zertifiziert.',
}
const mail = { 'en-US': 'mail server that we operate', 'de-DE': 'Mailserver verarbeitet' }

/** The page has hydrated: the menu of the language opens only then. */
async function hydrated(page: Page) {
  await expect(async () => {
    await page.getByRole('banner').getByRole('button', { name: /^(Language|Sprache)/ }).click()
    await expect(page.getByRole('menuitemradio').first()).toBeVisible({ timeout: 1000 })
  }).toPass({ timeout: 15_000 })
  await page.getByRole('menuitemradio').first().press('Escape')
  // The menu fades out after Escape and stays in the page, outside the landmarks, until then.
  await expect(page.getByRole('menuitemradio')).toHaveCount(0)
}

for (const locale of locales) {
  for (const name of ['imprint', 'privacy'] as const) {
    test(`the ${name} page names the operator in ${locale}`, async ({ page }) => {
      await page.goto(`/${locale}/${name}`)
      await hydrated(page)
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(titles[locale][name])
      await expect(page).toHaveTitle(`${titles[locale][name]} | Static Server`)
      expect(await expectSiteCopy(page, locale)).toContain('Static Server')
      await expect(page.getByRole('main').getByText('Example Operator').first()).toBeVisible()
      await expect(page.getByRole('main').getByRole('link', { name: 'legal@example.com' }).first()).toBeVisible()
      expect(await page.content()).not.toContain('__ss_')
      const result = await new AxeBuilder({ page }).analyze()
      expect(result.violations.map((v) => `${v.id}: ${v.help}`)).toEqual([])
    })
  }

  test(`the imprint has the note on consumer dispute resolution in ${locale}`, async ({ page }) => {
    await page.goto(`/${locale}/imprint`)
    await expect(page.getByRole('main')).toContainText(disputeResolution[locale])
  })

  test(`the privacy page has the blocks of the deployment and the storage keys in ${locale}`, async ({ page }) => {
    await page.goto(`/${locale}/privacy`)
    await hydrated(page)
    for (const heading of blocks[locale]) {
      await expect(page.getByRole('heading', { name: heading })).toBeVisible()
    }
    await expect(page.getByText(cloudflareContract[locale])).toBeVisible()
    await expect(page.getByText(mail[locale])).toBeVisible()
    for (const paragraph of siteStorage[locale]) {
      await expect(page.getByText(paragraph)).toBeVisible()
    }
    for (const key of ['static_server_way', 'static_server_variant', 'nuxt-color-mode', 'duxt:recent-pages', 'duxt:announcements', 'content_collection_docs', 'content_checksum_docs']) {
      await expect(page.getByRole('main')).toContainText(key)
    }
  })
}

for (const locale of locales) {
  for (const colorScheme of ['light', 'dark'] as const) {
    for (const width of [390, 820, 1440]) {
      test(`every page loads cleanly in ${locale}, ${colorScheme}, at ${width} pixels`, async ({ context, baseURL }) => {
        for (const path of ['', '/imprint', '/privacy']) {
          const page = await context.newPage()
          const problems = await watch(page, baseURL)
          await page.emulateMedia({ colorScheme })
          await page.setViewportSize({ width, height: 900 })
          await page.goto(`/${locale}${path}`)
          await hydrated(page)
          await page.waitForLoadState('networkidle')
          const sideways = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
          expect(sideways, `${path} scrolls sideways`).toBeLessThanOrEqual(0)
          expect(problems).toEqual([])
          await page.close()
        }
      })
    }
  }
}

test('a visit stores no language, and a choice is kept without a cookie', async ({ page, context, baseURL }) => {
  const problems = await watch(page, baseURL)
  await page.goto('/en-US')
  await hydrated(page)
  expect(await context.cookies()).toEqual([])
  expect(await page.evaluate(() => localStorage.getItem('ui-locale'))).toBeNull()

  await page.getByRole('button', { name: 'Language: English' }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await page.waitForURL(address('de-DE', ''))
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(/gehärtetes Basis-Image/)
  await page.waitForLoadState('networkidle')
  expect(problems).toEqual([])
  expect(await page.evaluate(() => localStorage.getItem('ui-locale'))).toBe('de-DE')
  expect(await context.cookies()).toEqual([])

  for (const path of ['', '/imprint', '/privacy']) {
    await page.goto(path || '/')
    await page.waitForURL(address('de-DE', path))
  }
})

for (const [language, target] of [['de-DE', 'de-DE'], ['fr-FR', 'en-US']] as const) {
  test.describe(`a browser in ${language}`, () => {
    test.use({ locale: language })

    test(`gets ${target} without a choice`, async ({ page }) => {
      for (const path of ['', '/imprint', '/privacy']) {
        await page.goto(path || '/')
        await page.waitForURL(address(target, path))
      }
    })
  })
}
