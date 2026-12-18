// SPDX-License-Identifier: Apache-2.0

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

const app = join(dirname(fileURLToPath(import.meta.url)), '..')

// A module that logs an error ends up here as `[name]  ERROR  ...`, the build itself as ` ERROR  ...`.
const errorLine = /^(\[[^\]]+\])?\s*ERROR\b/

test('the build under a base path logs no error and writes the robots.txt of the app', () => {
  const run = spawnSync('pnpm', ['exec', 'nuxt', 'generate'], {
    cwd: app,
    encoding: 'utf8',
    env: {
      ...process.env,
      NO_COLOR: '1',
      NUXT_APP_BASE_URL: '/docs',
      DOCS_SITE_URL: 'https://example.com/docs',
    },
  })
  const output = `${run.stdout}${run.stderr}`
  assert.equal(run.status, 0, output)
  const errors = output.split('\n').filter((line) => errorLine.test(line.trim()))
  assert.deepEqual(errors, [], 'the build logged errors')

  const lines = readFileSync(join(app, '.output/public/robots.txt'), 'utf8').split('\n')
  assert.ok(lines.includes('User-agent: *'))
  assert.ok(lines.includes('Allow: /'))
  assert.deepEqual(
    lines.filter((line) => line.startsWith('Sitemap:')),
    ['Sitemap: https://example.com/docs/sitemap_index.xml'],
  )
})
