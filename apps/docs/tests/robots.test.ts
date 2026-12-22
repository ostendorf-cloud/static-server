// SPDX-License-Identifier: Apache-2.0

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { cpSync, mkdirSync, readdirSync, readFileSync, rmSync, symlinkSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

const app = join(dirname(fileURLToPath(import.meta.url)), '..')

// The test builds a copy of the app, so that it can run next to the checks that build the app: the
// copy has its own build folder, output and content database. It lies as deep below the root of the
// repository as the app, so that relative paths still find the docs folder.
const copy = join(app, '../../.task/robots-test')

// What an install or a build writes into the folder of the app.
const notCopied = new Set(['node_modules', '.nuxt', '.output', '.data', 'dist'])

function copyApp(): void {
  rmSync(copy, { recursive: true, force: true })
  cpSync(app, copy, { recursive: true, filter: (from) => !notCopied.has(relative(app, from)) })
  mkdirSync(join(copy, 'node_modules'))
  // One link for each installed entry: a link to the whole folder would share .cache again.
  for (const name of readdirSync(join(app, 'node_modules'))) {
    if (name !== '.cache') {
      symlinkSync(join(app, 'node_modules', name), join(copy, 'node_modules', name))
    }
  }
}

// A module that logs an error ends up here as `[name]  ERROR  ...`, the build itself as ` ERROR  ...`.
const errorLine = /^(\[[^\]]+\])?\s*ERROR\b/

test('the build under a base path logs no error and writes the robots.txt of the app', () => {
  copyApp()
  // Not through pnpm: the copy is no package of the workspace.
  const run = spawnSync(join(copy, 'node_modules/.bin/nuxt'), ['generate'], {
    cwd: copy,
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

  const lines = readFileSync(join(copy, '.output/public/robots.txt'), 'utf8').split('\n')
  assert.ok(lines.includes('User-agent: *'))
  assert.ok(lines.includes('Allow: /'))
  assert.deepEqual(
    lines.filter((line) => line.startsWith('Sitemap:')),
    ['Sitemap: https://example.com/docs/sitemap_index.xml'],
  )
  // A failed run keeps the copy for a look at it.
  rmSync(copy, { recursive: true })
})
