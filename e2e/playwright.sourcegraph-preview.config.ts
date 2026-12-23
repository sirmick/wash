import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: './tests',
  testMatch: 'sourcegraph-ui.spec.ts',
  workers: 1,
  retries: 0,
  timeout: 120_000,
  expect: { timeout: 20_000 },
  reporter: 'line',
  outputDir: '/tmp/wash-sourcegraph-ui-preview/results',
  use: { headless: true, viewport: { width: 1440, height: 1000 }, trace: 'retain-on-failure' },
});
