import { defineConfig, devices } from '@playwright/test'

// The fix-data run: the data, er, compare and dash specs against one adapter on 55463 (own bundle, own binary, own output folder),
// real databases named w4_data*. Headless only. Run one family at a time: `playwright test -c playwright.fixdata.config.ts data-`.
process.env.DBV_ER_NAME = 'fixdata'
export default defineConfig({
  testDir: 'tests/e2e',
  testMatch: ['data-*.spec.ts', 'er-*.spec.ts', 'compare-*.spec.ts', 'dash-*.spec.ts'],
  globalSetup: './tests/e2e/fixdata-seed.ts',
  globalTeardown: './tests/e2e/fixdata-teardown.ts',
  outputDir: 'test-results-fixdata',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  snapshotPathTemplate: 'tests/e2e/__screenshots__/{arg}{ext}',
  use: { actionTimeout: 10_000, reducedMotion: 'reduce', baseURL: 'http://127.0.0.1:55463', trace: 'retain-on-failure', viewport: { width: 1440, height: 900 } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } }],
  webServer: { command: 'sh tests/e2e/serve-fixdata.sh', url: 'http://127.0.0.1:55463/health', reuseExistingServer: true, timeout: 240_000, stdout: 'ignore', stderr: 'pipe' },
})
