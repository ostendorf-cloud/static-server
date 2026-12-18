import { describe, expect, it } from 'vitest'
import { docsLink, normaliseUrl, pageUrl, readSettings, variables } from '../shared/settings'

describe('readSettings', () => {
  it('has the public addresses as defaults', () => {
    expect(readSettings({})).toEqual({
      siteUrl: 'https://static-server.dev',
      docsUrl: 'https://docs.static-server.dev',
      repositoryUrl: 'https://github.com/ostendorf-cloud/static-server',
      imprintUrl: '',
      privacyUrl: '',
      docsSitemap: '',
      basePath: '',
    })
  })

  it('takes every address from its variable and drops a trailing slash', () => {
    const settings = readSettings({
      [variables.siteUrl]: 'https://example.com/',
      [variables.docsUrl]: 'https://docs.example.com',
      [variables.repositoryUrl]: 'https://git.example.com/org/static-server///',
    })
    expect(settings).toMatchObject({
      siteUrl: 'https://example.com',
      docsUrl: 'https://docs.example.com',
      repositoryUrl: 'https://git.example.com/org/static-server',
    })
  })

  it('treats an empty variable as unset', () => {
    expect(readSettings({ [variables.docsUrl]: '  ' }).docsUrl).toBe('https://docs.static-server.dev')
  })

  it('refuses a value that is no http address and names the variable', () => {
    expect(() => readSettings({ [variables.docsUrl]: 'docs.example.com' })).toThrow(/DOCS_SITE_URL/)
    expect(() => readSettings({ [variables.repositoryUrl]: 'ftp://example.com' })).toThrow(/http/)
  })
})

describe('normaliseUrl', () => {
  it('refuses a query and a fragment', () => {
    expect(() => normaliseUrl('X', 'https://example.com/?a=1')).toThrow(/query/)
    expect(() => normaliseUrl('X', 'https://example.com/#a')).toThrow(/fragment/)
  })
})

describe('docsLink', () => {
  it('has no link without a documentation address', () => {
    expect(docsLink({ ...readSettings({}), docsUrl: '' }, 'en-US')).toBeNull()
  })

  const settings = readSettings({})

  it('points English to the root of the documentation', () => {
    expect(docsLink(settings, 'en-US', '/getting-started')).toBe('https://docs.static-server.dev/getting-started')
    expect(docsLink(settings, 'en-US')).toBe('https://docs.static-server.dev')
  })

  it('points German below /de-DE', () => {
    expect(docsLink(settings, 'de-DE', '/getting-started')).toBe(
      'https://docs.static-server.dev/de-DE/getting-started',
    )
  })
})

describe('pageUrl', () => {
  it('puts the locale into the address of the page', () => {
    expect(pageUrl(readSettings({}), 'de-DE')).toBe('https://static-server.dev/de-DE')
  })
})
