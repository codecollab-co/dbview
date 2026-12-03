import { defineConfig, devices } from '@playwright/test'

// One server: the e2e adapter (real core) serving the e2e build. See tests/e2e/serve.sh.
export default defineConfig({
  testDir: 'tests/e2e',
  // The feature suites (nav, work, data, er, compare, dash) have their own configs, ports and databases.
  testIgnore: /\/(nav|work|data|er|compare|dash)-[^/]*\.spec\.ts$/,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  snapshotPathTemplate: 'tests/e2e/__screenshots__/{arg}{ext}',
  use: { actionTimeout: 8000, reducedMotion: 'reduce', baseURL: 'http://127.0.0.1:55447', trace: 'retain-on-failure', viewport: { width: 1440, height: 900 } },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 }, launchOptions: { args: ['--enable-precise-memory-info'] } } }],
  webServer: { command: 'sh tests/e2e/serve.sh', url: 'http://127.0.0.1:55447/', reuseExistingServer: true, timeout: 180_000, stdout: 'ignore', stderr: 'pipe' },
})
