import { defineConfig, devices } from '@playwright/test'

// The ui-nav specs (tree, menus, detail views, groups, saved queries, history, settings, palette): own adapter on 55461,
// own build output, real databases. Always headless: a test run must never open a window over someone's work.
export default defineConfig({
  globalSetup: './tests/e2e/nav-seed.ts', // builds the databases the specs read; globalTeardown drops them
  globalTeardown: './tests/e2e/nav-teardown.ts',
  testDir: 'tests/e2e',
  testMatch: 'nav-*.spec.ts',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  outputDir: 'test-results-nav', // private: other suites clear the default test-results folder while they run,
  snapshotPathTemplate: 'tests/e2e/__screenshots__/{arg}{ext}',
  use: { headless: true, actionTimeout: 10_000, reducedMotion: 'reduce', baseURL: 'http://127.0.0.1:55461', trace: 'retain-on-failure', viewport: { width: 1440, height: 900 } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], headless: true, viewport: { width: 1440, height: 900 }, launchOptions: { args: ['--enable-precise-memory-info'] } } }],
  webServer: { command: 'sh tests/e2e/serve-nav.sh', url: 'http://127.0.0.1:55461/health', reuseExistingServer: true, timeout: 300_000, stdout: 'ignore', stderr: 'pipe' },
})
