// SPDX-License-Identifier: Apache-2.0

import { expect, test } from '@playwright/test'

// The server of this suite has no address, so it has removed every element that needs one. The page
// must hydrate without an error, and the elements next to a removed one must stay whole.
const locales = [
  { code: 'en-US', buttons: [/^Language/, /^Theme/], dark: 'Dark', missing: 'No operator data is set for this installation.' },
  { code: 'de-DE', buttons: [/^Sprache/, /^Darstellung/], dark: 'Dunkel', missing: 'Für diese Installation sind keine Angaben zum Betrieb hinterlegt.' },
]

for (const locale of locales) {
  test(`hydrates without an error when no address is set in ${locale.code}`, async ({ page }) => {
    const errors: string[] = []
    page.on('console', (message) => {
      if (message.type() === 'error') errors.push(message.text())
    })
    page.on('pageerror', (error) => errors.push(error.message))

    await page.goto(`/${locale.code}`)
    // A menu opens only after the page has hydrated: try again until it does.
    const buttons = page.getByRole('banner').getByRole('button')
    await expect(async () => {
      await buttons.nth(1).click()
      await expect(page.getByRole('menuitemradio', { name: locale.dark })).toBeVisible({ timeout: 1000 })
    }).toPass({ timeout: 15_000 })
    await page.keyboard.press('Escape')

    expect(errors).toEqual([])
    await expect(buttons).toHaveCount(2)
    await expect(buttons.nth(0)).toHaveAccessibleName(locale.buttons[0]!)
    await expect(buttons.nth(1)).toHaveAccessibleName(locale.buttons[1]!)
    await expect(page.locator('[data-ss-any]')).toHaveCount(0)
    await expect(page.getByRole('contentinfo').getByRole('link', { name: /Imprint|Impressum|Privacy|Datenschutz/ })).toHaveCount(0)
  })

  for (const path of ['imprint', 'privacy']) {
    test(`the ${path} page without an operator shows one sentence in ${locale.code}`, async ({ page }) => {
      const errors: string[] = []
      page.on('console', (message) => {
        if (message.type() === 'error') errors.push(message.text())
      })
      page.on('pageerror', (error) => errors.push(error.message))

      await page.goto(`/${locale.code}/${path}`)
      await expect(page.getByText(locale.missing)).toBeVisible()
      await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
      await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveCount(0)
      await expect(page.locator('[data-ss-operator]')).toHaveCount(0)
      expect(errors).toEqual([])
    })
  }
}
