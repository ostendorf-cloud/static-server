// SPDX-License-Identifier: Apache-2.0

// The snippets of the page. Every one is a code block of the documentation, and
// tests/snippets.test.ts fails when the two differ. Each one was also run against a built image.

export type Way = 'image' | 'folder' | 'brew'
export type Variant = 'site' | 'spa'

export const ways: readonly Way[] = ['image', 'folder', 'brew']
export const variants: readonly Variant[] = ['site', 'spa']

const image = 'ghcr.io/ostendorf-cloud/static-server:0.1.0'

const containerfile = `FROM ${image}
COPY public /public
COPY static-server.yaml /static-server.yaml
RUN ["/static-server", "check"]`

const run = (values: string, name: string) => `podman run --rm --read-only --cap-drop=ALL --publish 127.0.0.1:3000:3000 \\
${values} \\
  ${name}`

const runFolder = (values: string) => `podman run --rm --read-only --cap-drop=ALL --publish 127.0.0.1:3000:3000 \\
  --volume "$PWD/public:/public:ro" \\
  --volume "$PWD/static-server.yaml:/static-server.yaml:ro" \\
${values} \\
  ${image}`

const siteValues = `  --env STATIC_SERVER_PUBLIC_URL=https://example.com/app \\
  --env STATIC_SERVER_VAR_DOCS_URL=https://example.com/docs`
const spaValues = `  --env STATIC_SERVER_VAR_API_URL=https://api.example.com`

// The binary without a container, from version 0.2.0 on. The manifest lies next to the folder,
// as in the other ways.
const brew = 'brew install ostendorf-cloud/tap/static-server'
const serve = (flags: string) => `static-server serve --manifest static-server.yaml ${flags} public`

/** The first thing to copy, for each way to use the image. */
export const setup: Record<Way, string> = {
  image: containerfile,
  folder: runFolder(siteValues),
  brew,
}

/** The manifest of each kind of site. */
export const manifests: Record<Variant, string> = {
  site: `variables:
  docs_url: {type: url}`,
  spa: `mode: spa

variables:
  api_url: {type: url, required: true}

runtime_config:
  path: /config.json
  variables: [api_url]

csp:
  connect: ["\${api_url}"]

robots:
  noindex: true`,
}

/** The commands to build and start a site, for each way and each kind of site. */
export const start: Record<Way, Record<Variant, string>> = {
  image: {
    site: `podman build --tag my-site .
${run(siteValues, 'my-site')}`,
    spa: `podman build --tag my-app .
${run(spaValues, 'my-app')}`,
  },
  folder: {
    site: runFolder(siteValues),
    spa: runFolder(spaValues),
  },
  brew: {
    site: serve('--public-url https://example.com/app --var docs_url=https://example.com/docs'),
    spa: serve('--var api_url=https://api.example.com'),
  },
}
