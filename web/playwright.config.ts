import { defineConfig } from '@playwright/test';

const executablePath = process.env.CEAP_CHROMIUM_PATH || undefined;

export default defineConfig({
  testDir: 'e2e',
  testMatch: /demo\..*spec\.ts/,
  timeout: 30_000,
  use: { baseURL: 'http://127.0.0.1:5173', launchOptions: { executablePath } },
  webServer: {
    command: 'npx vite --mode demo --host 127.0.0.1 --port 5173 --strictPort',
    url: 'http://127.0.0.1:5173',
    reuseExistingServer: false,
    timeout: 60_000,
  },
});
