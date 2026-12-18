// SPDX-License-Identifier: Apache-2.0

import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'

const locales = [
  { code: 'en-US', heading: /hardened base image/, docs: 'Documentation', language: /^Language/ },
  { code: 'de-DE', heading: /gehärtetes Basis-Image/, docs: 'Dokumentation', language: /^Sprache/ },
]

for (const locale of locales) {
  test.describe(locale.code, () => {
    test('shows the headline, the picture and no accessibility finding', async ({ page }) => {
      await page.goto(`/${locale.code}`)
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(locale.heading)
      await expect(page.getByText('static-server.yaml').first()).toBeVisible()
      await expect(page.getByText('"msg":"starting"')).toBeVisible()
      const result = await new AxeBuilder({ page }).analyze()
      expect(result.violations.map((v) => `${v.id}: ${v.help}`)).toEqual([])
    })

    test('has the header in the order of the skill', async ({ page }) => {
      await page.goto(`/${locale.code}`)
      const header = page.getByRole('banner')
      const names = await header.getByRole('link').or(header.getByRole('button')).allTextContents()
      expect(names.length).toBeGreaterThanOrEqual(3)
      const buttons = header.getByRole('button')
      await expect(buttons.nth(0)).toHaveAccessibleName(locale.language)
      await expect(header.getByRole('link', { name: locale.docs })).toHaveAttribute('href', /docs\.example\.com/)
      await expect(header.getByRole('link', { name: /GitHub|Repository/ })).toHaveAttribute(
        'href',
        'https://github.com/example/static-server',
      )
    })

    test('links to the imprint and not to a privacy policy that is not set', async ({ page }) => {
      await page.goto(`/${locale.code}`)
      const footer = page.getByRole('contentinfo')
      await expect(footer.getByRole('link', { name: /Imprint|Impressum/ })).toHaveAttribute(
        'href',
        'https://example.com/imprint',
      )
      await expect(footer.getByRole('link', { name: /Privacy|Datenschutz/ })).toHaveCount(0)
    })
  })
}

test('the color mode control switches to dark and keeps the choice', async ({ page }) => {
  await page.goto('/en-US')
  // The page is prerendered, so a click before the page has loaded opens nothing: try again until it does.
  await expect(async () => {
    await page.getByRole('button', { name: /^Theme/ }).click()
    await expect(page.getByRole('menuitemradio', { name: 'Dark' })).toBeVisible({ timeout: 1000 })
  }).toPass({ timeout: 15_000 })
  await page.getByRole('menuitemradio', { name: 'Dark' }).click()
  await expect(page.locator('html.dark')).toHaveCount(1)
  await page.reload()
  await expect(page.locator('html.dark')).toHaveCount(1)
})

test('the choice of the way and of the kind of site changes the examples and is kept', async ({ page }) => {
  await page.goto('/en-US')
  const way = page.getByLabel('How to use it')
  await expect(page.getByText('COPY static-server.yaml').first()).toBeVisible()
  // The page is prerendered: select again until the page has loaded and takes the choice.
  await expect(async () => {
    await way.selectOption('folder')
    await expect(page.getByText('--volume "$PWD/public:/public:ro"').first()).toBeVisible({ timeout: 1000 })
  }).toPass({ timeout: 15_000 })
  await page.getByRole('tab', { name: 'Single page app' }).click()
  await expect(page.getByText('mode: spa')).toBeVisible()
  await expect(page.getByText('STATIC_SERVER_VAR_API_URL=https://api.example.com')).toBeVisible()
  await page.reload()
  await expect(page.getByLabel('How to use it')).toHaveValue('folder')
  await expect(page.getByRole('tab', { name: 'Single page app' })).toHaveAttribute('data-state', 'active')
})

test('the comparison section links to the page of the documentation', async ({ page }) => {
  await page.goto('/en-US')
  await expect(page.getByRole('link', { name: 'Read the comparison' })).toHaveAttribute(
    'href',
    /docs\.example\.com\/getting-started\/compare-with-other-servers/,
  )
})

test('an unknown address answers 404 with the page of the site', async ({ page }) => {
  const response = await page.goto('/no-such-page')
  expect(response?.status()).toBe(404)
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
})

// No text may be cut off: a code block wraps its long lines, and the page never scrolls sideways.
for (const width of [1440, 360]) {
  for (const locale of ['en-US', 'de-DE']) {
    test(`no code block hides text at ${width} pixels in ${locale}`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 })
      await page.goto(`/${locale}`)
      const blocks = await page.locator('pre').evaluateAll((nodes) =>
        nodes.map((node) => ({
          text: (node.textContent ?? '').slice(0, 30),
          hidden: node.scrollWidth - node.clientWidth,
        })),
      )
      expect(blocks.length).toBeGreaterThanOrEqual(3)
      expect(blocks.filter((block) => block.hidden > 1)).toEqual([])
      const sideways = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
      expect(sideways).toBeLessThanOrEqual(0)
    })
  }
}
