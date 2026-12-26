// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest'
import { siteStorage } from '../app/legal/text'

// The German text is the binding one, so the English one has to say the same: the same paragraphs
// with the same names of what the browser stores.
const keys = (paragraphs: readonly string[]) =>
  paragraphs.map((text) => [...text.matchAll(/[„"]([a-z0-9_:-]+)[“"]/g)].map((match) => match[1]))

describe('the text on the local storage', () => {
  it('has the same paragraphs and names the same keys in both languages', () => {
    expect(siteStorage['en-US']).toHaveLength(siteStorage['de-DE'].length)
    expect(keys(siteStorage['en-US'])).toEqual(keys(siteStorage['de-DE']))
    expect(keys(siteStorage['de-DE']).flat()).toHaveLength(7)
  })
})
