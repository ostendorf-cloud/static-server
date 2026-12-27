// SPDX-License-Identifier: Apache-2.0

import type { ConsoleMessage, Page } from '@playwright/test'

/** Collects everything that must not happen while a page is used. */
export async function watch(
  page: Page,
  baseURL: string | undefined,
  expectedError?: (message: ConsoleMessage) => boolean,
): Promise<string[]> {
  if (!baseURL) throw new Error('The landing tests require a baseURL')
  const { origin } = new URL(baseURL)
  const problems: string[] = []
  page.on('request', (request) => {
    const url = new URL(request.url())
    if (url.protocol !== 'data:' && url.protocol !== 'blob:' && url.origin !== origin) {
      problems.push(`Request to another origin: ${url.href}`)
    }
  })
  page.on('requestfailed', (request) => {
    problems.push(`Request failed: ${request.url()} ${request.failure()?.errorText}`)
  })
  page.on('console', (message) => {
    if (message.type() === 'error' && expectedError?.(message)) return
    if (message.type() === 'error' || message.type() === 'warning') problems.push(message.text())
  })
  page.on('pageerror', (error) => problems.push(error.message))
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      console.error(`CSP violation: ${event.violatedDirective} ${event.blockedURI}`)
    })
  })
  return problems
}
