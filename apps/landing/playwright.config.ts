// SPDX-License-Identifier: Apache-2.0

import { defineConfig, devices } from '@playwright/test'

// The suite runs against the real server: `bin/static-server` serves the build with the
// placeholders of the image, as the container does. `task check:landing-e2e` builds both first.
const port = 4273
// The same build on a server without a single address: every element the server can remove is gone.
const emptyPort = 4274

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
    { name: 'chromium', testIgnore: '**/empty.spec.ts', use: { ...devices['Desktop Chrome'] } },
    {
      name: 'empty',
      testMatch: '**/empty.spec.ts',
      use: { ...devices['Desktop Chrome'], baseURL: `http://127.0.0.1:${emptyPort}` },
    },
  ],
  webServer: [
    server(port, {
      STATIC_SERVER_VAR_DOCS_URL: 'https://docs.example.com',
      STATIC_SERVER_VAR_REPOSITORY_URL: 'https://github.com/example/static-server',
      STATIC_SERVER_VAR_IMPRINT_URL: 'https://example.com/imprint',
    }),
    server(emptyPort, {}),
  ],
})
