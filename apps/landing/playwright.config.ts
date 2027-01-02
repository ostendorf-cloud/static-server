// SPDX-License-Identifier: Apache-2.0

import { defineConfig, devices } from '@playwright/test'

// The suite runs against the real server: `bin/static-server` serves the build with the
// placeholders of the image, as the container does. `task check:landing-e2e` builds both first.
const port = 4273
// The same build on a server without a single address: every element the server can remove is gone.
const emptyPort = 4274
// The same build with an operator, but without a single setting for a provider.
const operatorPort = 4275

// An invented operator with all twelve values.
const operator = Object.fromEntries(
  Object.entries({
    NAME: 'Example Operator',
    STREET: 'Example Street 1',
    POSTAL_CODE: '12345',
    CITY: 'Example City',
    EMAIL: 'legal@example.com',
    COUNTRY: 'Exampleland',
    PHONE: '+00 000 000000',
    REPRESENTATIVE: 'Example Representative',
    REGISTER: 'Example Register HRB 1',
    VAT_ID: 'XX000000000',
    CONTENT_RESPONSIBLE: 'Example Editor',
    DATA_PROTECTION: 'privacy@example.com',
  }).map(([name, value]) => [`STATIC_SERVER_VAR_OPERATOR_${name}`, value]),
)

const server = (listen: number, addresses: Record<string, string>) => ({
  command: '../../bin/static-server serve',
  url: `http://127.0.0.1:${listen}/en-US`,
  reuseExistingServer: false,
  env: {
    STATIC_SERVER_DIR: '.output/public',
    STATIC_SERVER_MANIFEST: '../../build/landing/static-server.yaml',
    STATIC_SERVER_LISTEN_ADDR: `127.0.0.1:${listen}`,
    STATIC_SERVER_PUBLIC_URL: `http://127.0.0.1:${listen}`,
    ...addresses,
  },
})

export default defineConfig({
  testDir: 'e2e',
  testMatch: '**/*.spec.ts',
  fullyParallel: true,
  retries: 0,
  reporter: [['list']],
  use: { baseURL: `http://127.0.0.1:${port}`, trace: 'off' },
  projects: [
    { name: 'chromium', testIgnore: ['**/empty.spec.ts', '**/operator.spec.ts'], use: { ...devices['Desktop Chrome'] } },
    {
      name: 'empty',
      testMatch: '**/empty.spec.ts',
      use: { ...devices['Desktop Chrome'], baseURL: `http://127.0.0.1:${emptyPort}` },
    },
    {
      name: 'operator',
      testMatch: '**/operator.spec.ts',
      use: { ...devices['Desktop Chrome'], baseURL: `http://127.0.0.1:${operatorPort}` },
    },
  ],
  webServer: [
    server(port, {
      STATIC_SERVER_VAR_DOCS_URL: 'https://docs.example.com',
      STATIC_SERVER_VAR_REPOSITORY_URL: 'https://github.com/example/static-server',
      STATIC_SERVER_VAR_IMPRINT_URL: 'https://example.com/imprint',
      ...operator,
      // Own hardware and a rented server exclude each other: the rented server wins.
      STATIC_SERVER_VAR_PRIVACY_HETZNER_HOSTING: 'on',
      STATIC_SERVER_VAR_PRIVACY_CLOUDFLARE: 'on',
      STATIC_SERVER_VAR_PRIVACY_HETZNER_MAIL: 'on',
    }),
    server(emptyPort, {}),
    server(operatorPort, operator),
  ],
})
