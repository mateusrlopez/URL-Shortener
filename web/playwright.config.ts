import { defineConfig, devices } from '@playwright/test'

// The end-to-end tests run against the environment started by `make up`, on the
// same ports, see deploy/compose.yaml.
export default defineConfig({
  testDir: 'e2e',
  // A test that fails once has failed.
  retries: 0,
  forbidOnly: !!process.env.CI,
  reporter: [['list'], ['html', { open: 'never' }]],
  use: {
    baseURL: `http://app.localhost:${process.env.NGINX_PORT || 8080}`,
    // A trace would keep cookies and passwords in the report that CI uploads.
    screenshot: 'only-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
})
