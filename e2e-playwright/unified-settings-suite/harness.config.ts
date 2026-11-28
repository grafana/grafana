// Standalone config for machines where the repo's playwright.config.ts cannot load (@grafana/plugin-e2e needs built
// workspace packages). Uses the system chromium. Run from this directory:
//   cd e2e-playwright/unified-settings-suite
//   GRAFANA_URL=http://localhost:3100 ../../node_modules/.bin/playwright test -c harness.config.ts
// (use the repo's own @playwright/test runner: a second copy on NODE_PATH makes test() throw "did not expect test()")
// Screenshots of key pages go to $SHOTS_DIR (default /tmp/h19-e2e/shots).
import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  testDir: '.',
  testMatch: /.*\.spec\.ts/,
  fullyParallel: false,
  workers: 1,
  timeout: 90_000,
  expect: { timeout: 20_000 },
  reporter: [['list']],
  outputDir: process.env.PW_OUTPUT ?? '/tmp/h19-e2e/results',
  use: {
    ...devices['Desktop Chrome'],
    baseURL: process.env.GRAFANA_URL ?? 'http://localhost:3100',
    launchOptions: {
      executablePath: process.env.CHROMIUM ?? '/run/current-system/sw/bin/chromium',
      args: ['--no-sandbox'],
    },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
});
