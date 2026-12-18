// SPDX-License-Identifier: Apache-2.0

// The comparison page of the documentation is written in Markdown. Its table is made from the data
// file data/compare.json, and tests/compare.test.ts fails when the page and the file differ.
//
// The page uses the comparison of the theme: a cell that starts with Yes, No, Partly or Not
// documented becomes a mark (`:yes`, `:no`, `:partly`, `:unknown`) with the rest as its note and a
// link to the source behind it. Any other cell is a plain value, linked to its source.

export type Locale = 'en' | 'de'
type Text = Record<Locale, string>

export interface Cell extends Text {
  source: string | null
}

export interface CompareData {
  checked: string
  groups: { id: string; label: Text }[]
  tools: { id: string; name: string; url: string }[]
  rows: { id: string; group: string; label: Text; cells: Record<string, Cell> }[]
}

const answers: Record<Locale, [string, string][]> = {
  en: [
    ['Not documented', 'unknown'],
    ['Yes', 'yes'],
    ['No', 'no'],
    ['Partly', 'partly'],
  ],
  de: [
    ['Nicht dokumentiert', 'unknown'],
    ['Ja', 'yes'],
    ['Nein', 'no'],
    ['Teilweise', 'partly'],
  ],
}

const sourceLabel: Record<Locale, string> = { en: 'Source', de: 'Quelle' }

/** One cell as Markdown of the page. */
export function compareCell(cell: Cell, locale: Locale): string {
  const text = cell[locale]
  const link = cell.source ? `[${sourceLabel[locale]}](${cell.source})` : ''
  for (const [word, mark] of answers[locale]) {
    if (text !== word && !text.startsWith(`${word}. `)) continue
    const note = text.slice(word.length).replace(/^\.\s*/, '')
    const inner = [note ? `${note}.` : '', link].filter(Boolean).join(' ')
    return inner ? `:${mark}[${inner}]` : `:${mark}`
  }
  return cell.source ? `[${text}](${cell.source})` : text
}

/** The table as Markdown: one row for each feature under a row for its group. */
export function compareTable(data: CompareData, locale: Locale): string {
  const names = data.tools.map((tool) => `[${tool.name}](${tool.url})`)
  const empty = data.tools.map(() => '').join(' | ')
  const lines = [`| | ${names.join(' | ')} |`, `|${['', ...names].map(() => '---').join('|')}|`]
  for (const group of data.groups) {
    lines.push(`| **${group.label[locale]}** | ${empty} |`)
    for (const row of data.rows.filter((item) => item.group === group.id)) {
      const cells = data.tools.map((tool) => {
        const cell = row.cells[tool.id]
        if (!cell) throw new Error(`the row ${row.id} has no cell for ${tool.id}`)
        return compareCell(cell, locale)
      })
      lines.push(`| ${[row.label[locale], ...cells].join(' | ')} |`)
    }
  }
  return lines.join('\n')
}
