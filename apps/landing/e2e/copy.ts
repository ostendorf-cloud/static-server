// SPDX-License-Identifier: Apache-2.0

import { expect, type Page } from '@playwright/test'
import { checkCopy } from '../scripts/i18n-check-lib'

export async function expectSiteCopy(page: Page, locale: string) {
  const home = locale === 'de-DE' ? 'zum Seitenanfang' : 'to the top of the page'
  const header = page.getByRole('banner')
  await expect(header.getByRole('link', { name: `Static Server, ${home}`, exact: true })).toContainText('Static Server')
  await expect(page.getByRole('contentinfo')).toContainText('Static Server')
  await expect(page.locator('meta[property="og:site_name"]')).toHaveAttribute('content', 'Static Server')
  const title = await page.title()
  const description = await page.locator('meta[name="description"]').getAttribute('content') ?? ''
  expect(description).toBeTruthy()
  await expect(page.locator('meta[property="og:title"]')).toHaveAttribute('content', title)
  await expect(page.locator('meta[property="og:description"]')).toHaveAttribute('content', description)
  const body = await page.locator('body').innerText()
  expect(checkCopy({ name: locale, messages: { title, description, body } })).toEqual([])
  return description
}
