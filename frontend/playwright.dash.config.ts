import { defineConfig, devices } from '@playwright/test'

// The dashboards specs: own adapter on 55465, own build output (dist-e2e-dash), real databases (PostgreSQL w2_dash, demo read-only). Headless only.
export default defineConfig({
  testDir: 'tests/e2e',
  outputDir: 'test-results-dash',
  testMatch: 'dash-*.spec.ts',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: { actionTimeout: 10_000, reducedMotion: 'reduce', baseURL: 'http://127.0.0.1:55465', trace: 'retain-on-failure', viewport: { width: 1440, height: 900 } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } }],
  webServer: { command: 'sh tests/e2e/serve-dash.sh', url: 'http://127.0.0.1:55465/health', reuseExistingServer: true, timeout: 240_000, stdout: 'ignore', stderr: 'pipe' },
})
