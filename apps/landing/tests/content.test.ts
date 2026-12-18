// SPDX-License-Identifier: Apache-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8')

// The hero shows a manifest and the output of the server. Neither is typed for the page: the
// manifest is the one of the example site, and the output is what the example image printed.
describe('the content of the hero', () => {
  it('shows the manifest of the example site, unchanged', () => {
    expect(read('../content/manifest.yaml')).toBe(read('../../../build/examples/site/static-server.yaml'))
  })

  it('shows the lines of a real start and stop', () => {
    const lines = read('../content/start-output.txt').trimEnd().split('\n')
    expect(lines[0]).toBe('$ static-server check')
    expect(lines[1]).toMatch(/^ok: mode site, \d+ HTML documents, \d+ files with placeholders$/)
    const logs = lines.filter((line) => line.startsWith('{')).map((line) => JSON.parse(line))
    expect(logs.map((entry) => entry.msg)).toEqual(['starting', 'listening', 'shutting down'])
    expect(logs[0]).toMatchObject({ dir: '/public', mode: 'site', tls: false })
  })
})
