import { defineConfig, devices } from '@playwright/test'

// The er specs: own adapter on 55464, own build output (dist-e2e-er), real databases. Headless only.
process.env.DBV_ER_NAME = 'er'
process.env.DBV_ER_PORT = '55464'

export default defineConfig({
  testDir: 'tests/e2e',
  outputDir: 'test-results-er',
  testMatch: 'er-*.spec.ts',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  snapshotPathTemplate: 'tests/e2e/__screenshots__/{arg}{ext}',
  use: { actionTimeout: 10_000, reducedMotion: 'reduce', baseURL: 'http://127.0.0.1:55464', trace: 'retain-on-failure', viewport: { width: 1440, height: 900 } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } }],
  webServer: { command: 'sh tests/e2e/serve-er.sh', url: 'http://127.0.0.1:55464/health', reuseExistingServer: true, timeout: 240_000, stdout: 'ignore', stderr: 'pipe' },
})
