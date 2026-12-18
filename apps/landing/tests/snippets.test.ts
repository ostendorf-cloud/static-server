// SPDX-License-Identifier: Apache-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { manifests, setup, start } from '../content/snippets'

const read = (path: string) => readFileSync(new URL(`../../../${path}`, import.meta.url), 'utf8')

/** The fenced code blocks of a Markdown file, in order, as text. */
function blocks(path: string): string[] {
  return [...read(path).matchAll(/^```[a-z]*\n([\s\S]*?)\n```$/gm)].map((match) => match[1] ?? '')
}

const firstSite = ['docs/01.getting-started/2.first-site.md', 'docs/de/01.getting-started/2.first-site.md']
const spaGuide = ['docs/02.guides/2.run-a-single-page-app.md', 'docs/de/02.guides/2.run-a-single-page-app.md']

// Every snippet of the page is a code block of the README or of the documentation, in both
// languages. Each one was run against a built image before it went into the documentation.
describe('the snippets of the page', () => {
  it('show the Containerfile and the manifest of the README', () => {
    const readme = blocks('README.md')
    expect(readme).toContain(setup.image)
    expect(readme).toContain(manifests.site)
  })

  for (const path of firstSite) {
    describe(path, () => {
      const found = blocks(path)

      it('has the manifest, the Containerfile, the build and the run of a site', () => {
        expect(found).toContain(manifests.site)
        expect(found.map((block) => block.replace(/@sha256:<digest>/, ''))).toContain(setup.image)
        const [build, run] = start.image.site.split('\n', 2) as [string, string]
        expect(found).toContain(build)
        expect(found).toContain(start.image.site.slice(build.length + 1))
        expect(run.startsWith('podman run')).toBe(true)
      })

      it('has the run from a mounted folder', () => {
        expect(found).toContain(start.folder.site)
        expect(setup.folder).toBe(start.folder.site)
      })
    })
  }

  for (const path of spaGuide) {
    describe(path, () => {
      const found = blocks(path)

      it('has the manifest of a single page app', () => {
        expect(found).toContain(manifests.spa)
      })

      it('has the run of an image, up to the name of the image', () => {
        const run = start.image.spa.slice(start.image.spa.indexOf('podman run'))
        expect(found).toContain(run.replace('my-app', 'localhost/static-server-example-spa:dev'))
      })

      it('has the run from a mounted folder', () => {
        expect(found).toContain(start.folder.spa)
      })
    })
  }

  for (const path of ['docs/02.guides/7.run-without-a-container.md', 'docs/de/02.guides/7.run-without-a-container.md']) {
    it(`${path} has the install with Homebrew and the start of the binary`, () => {
      const found = blocks(path)
      expect(found).toContain(setup.brew)
      expect(found).toContain(start.brew.site)
      expect(found).toContain(start.brew.spa)
    })
  }
})
