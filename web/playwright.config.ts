import { defineConfig } from '@playwright/test';

const executablePath = process.env.CEAP_CHROMIUM_PATH || undefined;
const port = process.env.CEAP_E2E_PORT || '5173';
const baseURL = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: 'e2e',
  testMatch: /demo\..*spec\.ts/,
  timeout: 30_000,
  use: { baseURL, launchOptions: { executablePath } },
  webServer: {
    command: `npx vite --mode demo --host 127.0.0.1 --port ${port} --strictPort`,
    url: baseURL,
    reuseExistingServer: false,
    timeout: 60_000,
  },
});
