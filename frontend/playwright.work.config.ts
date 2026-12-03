import { defineConfig, devices } from '@playwright/test'

// The ui-work specs (results, editing, editor, AI panel): own adapter on 55462, own build output, real databases.
// Always headless: a test run must never open a window over someone's work.
export default defineConfig({
  testDir: 'tests/e2e',
  testMatch: 'work-*.spec.ts',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  outputDir: 'test-results-work',
  snapshotPathTemplate: 'tests/e2e/__screenshots__/{arg}{ext}',
  use: { headless: true, screenshot: 'only-on-failure', actionTimeout: 10_000, reducedMotion: 'reduce', baseURL: 'http://127.0.0.1:55462', trace: 'retain-on-failure', viewport: { width: 1440, height: 900 } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], headless: true, viewport: { width: 1440, height: 900 }, launchOptions: { args: ['--enable-precise-memory-info'] } } }],
  webServer: { command: 'sh tests/e2e/serve-work.sh', url: 'http://127.0.0.1:55462/health', reuseExistingServer: true, timeout: 300_000, stdout: 'ignore', stderr: 'pipe' },
})
