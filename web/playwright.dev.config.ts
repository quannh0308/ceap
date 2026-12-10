import { defineConfig } from '@playwright/test';

const executablePath = process.env.CEAP_CHROMIUM_PATH || undefined;

export default defineConfig({
  testDir: 'e2e',
  testMatch: /dev\..*spec\.ts/,
  timeout: 60_000,
  use: { baseURL: process.env.CEAP_E2E_URL, launchOptions: { executablePath } },
});
