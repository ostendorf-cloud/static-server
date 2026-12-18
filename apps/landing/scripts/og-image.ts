// SPDX-License-Identifier: Apache-2.0

// `task landing:og-images`: makes the picture for link previews, one for each language.
//
// A link preview wants a picture of 1200 by 630 pixels from the own origin. The picture shows the
// name, the headline of the page and the three lines of a Containerfile, drawn as SVG and saved as
// PNG. The texts come from the message files, so the picture says what the page says. The files are
// committed: a build needs no font. Run it again after the headline or the lines changed.
import { mkdir, readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import sharp from 'sharp'
import { locales } from '../shared/settings.ts'
import { ogHeight, ogName, ogWidth } from '../shared/og.ts'

const outDir = fileURLToPath(new URL('../public/og', import.meta.url))
const localeDir = fileURLToPath(new URL('../i18n/locales', import.meta.url))

// The colours of the light theme of the page. This script is the only place besides the token file.
const background = '#ffffff'
const foreground = '#1d2024'
const accent = '#00656e'
const muted = '#5c6670'
const panel = '#f1f3f5'

const lines = [
  'FROM ghcr.io/ostendorf-cloud/static-server:<version>@sha256:<digest>',
  'COPY public /public',
  'COPY static-server.yaml /static-server.yaml',
]

const escape = (text: string) => text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

/** Breaks a text into lines of at most `width` characters, at spaces. */
export function wrap(text: string, width: number): string[] {
  const out: string[] = []
  let line = ''
  for (const word of text.split(' ')) {
    if (line !== '' && `${line} ${word}`.length > width) {
      out.push(line)
      line = word
    } else {
      line = line === '' ? word : `${line} ${word}`
    }
  }
  if (line !== '') out.push(line)
  return out
}

function svg(title: string): string {
  const titleLines = wrap(title, 30)
    .map((text, i) => `<text x="72" y="${190 + i * 66}" font-size="56" font-weight="700" fill="${foreground}">${escape(text)}</text>`)
    .join('')
  const code = lines
    .map((text, i) => `<text x="104" y="${450 + i * 38}" font-family="Menlo, Consolas, monospace" font-size="24" fill="${foreground}">${escape(text)}</text>`)
    .join('')
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${ogWidth}" height="${ogHeight}" viewBox="0 0 ${ogWidth} ${ogHeight}" font-family="-apple-system, 'Segoe UI', Helvetica, Arial, sans-serif">
<rect width="${ogWidth}" height="${ogHeight}" fill="${background}"/>
<rect x="72" y="64" width="36" height="36" rx="8" fill="none" stroke="${accent}" stroke-width="4"/>
<text x="124" y="92" font-size="32" font-weight="700" fill="${accent}">static-server</text>
${titleLines}
<rect x="72" y="396" width="1056" height="174" rx="16" fill="${panel}"/>
${code}
<text x="1128" y="60" text-anchor="end" font-size="24" fill="${muted}">Apache-2.0</text>
</svg>`
}

await mkdir(outDir, { recursive: true })
for (const locale of locales) {
  const messages = JSON.parse(await readFile(join(localeDir, `${locale}.json`), 'utf8')) as {
    hero: { title: string }
  }
  const target = join(outDir, ogName(locale))
  await sharp(Buffer.from(svg(messages.hero.title))).png({ compressionLevel: 9 }).toFile(target)
  console.log(`og-image: ${locale} -> ${target}`)
}
