// SPDX-License-Identifier: Apache-2.0

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { compareTable, type CompareData } from '../app/utils/compare-table.ts'

const root = join(dirname(fileURLToPath(import.meta.url)), '..', '..', '..')
const data = JSON.parse(readFileSync(join(root, 'apps/docs/data/compare.json'), 'utf8')) as CompareData
const pages = {
  en: 'docs/01.getting-started/3.compare-with-other-servers.md',
  de: 'docs/de/01.getting-started/3.compare-with-other-servers.md',
} as const

const tableOf = (path: string) =>
  readFileSync(join(root, path), 'utf8')
    .split('\n')
    .filter((line) => line.startsWith('|'))
    .join('\n')

for (const locale of ['en', 'de'] as const) {
  test(`the table of the comparison page (${locale}) is the one of the data file`, () => {
    assert.equal(tableOf(pages[locale]), compareTable(data, locale))
  })
}

test('every cell has a source unless it says that the point is not documented', () => {
  for (const row of data.rows) {
    for (const tool of data.tools) {
      const cell = row.cells[tool.id]
      assert.ok(cell, `${row.id} ${tool.id}`)
      if (cell.source === null) assert.equal(cell.en, 'Not documented', `${row.id} ${tool.id}`)
      else assert.match(cell.source, /^https:\/\//, `${row.id} ${tool.id}`)
    }
  }
})

test('both pages name the date of the check', () => {
  assert.equal(data.checked, '2026-12-18')
  assert.match(readFileSync(join(root, pages.en), 'utf8'), /Checked on 2026-12-18\./)
  assert.match(readFileSync(join(root, pages.de), 'utf8'), /Geprüft am 18\.12\.2026\./)
})
