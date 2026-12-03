import { defineConfig, devices } from '@playwright/test'

// The compare specs: own adapter on 55467, own build output (dist-e2e-compare), real databases. Headless only.
process.env.DBV_ER_NAME = 'compare'
process.env.DBV_ER_PORT = '55467'

export default defineConfig({
  testDir: 'tests/e2e',
  testMatch: 'compare-*.spec.ts',
  // Own folder: the other suites also use ./test-results and clear it while they run.
  outputDir: 'test-results-compare',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  snapshotPathTemplate: 'tests/e2e/__screenshots__/{arg}{ext}',
  use: { actionTimeout: 10_000, reducedMotion: 'reduce', baseURL: 'http://127.0.0.1:55467', trace: 'retain-on-failure', viewport: { width: 1440, height: 900 } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } }],
  webServer: { command: 'sh tests/e2e/serve-er.sh', url: 'http://127.0.0.1:55467/health', reuseExistingServer: true, timeout: 240_000, stdout: 'ignore', stderr: 'pipe' },
})
