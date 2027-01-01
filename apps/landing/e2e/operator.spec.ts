// SPDX-License-Identifier: Apache-2.0

import { expect, test } from '@playwright/test'

// The server of this suite has an operator and no setting for a provider, so the privacy page is
// there and must not name Cloudflare.
const titles = { 'en-US': 'Privacy policy', 'de-DE': 'Datenschutzerklärung' }

for (const [locale, title] of Object.entries(titles)) {
  test(`the privacy page does not name Cloudflare when its setting is off in ${locale}`, async ({ page }) => {
    await page.goto(`/${locale}/privacy`)
    await page.waitForLoadState('networkidle')
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(title)
    await expect(page.getByRole('main').getByText('Example Operator').first()).toBeVisible()
    await expect(page.getByRole('main')).not.toContainText('Cloudflare')
  })
}
