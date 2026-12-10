import { setupWorker } from 'msw/browser';
import type { AppConfig } from '../config';
import { buildDemoHandlers } from './handlers';

export const demoConfig: AppConfig = {
  stage: 'demo',
  apiUrl: '',
  clientId: 'demo',
  hostedUiDomain: '',
  redirectUri: '',
  demo: true,
  pollMs: 500,
};

export async function startDemo(): Promise<AppConfig> {
  await setupWorker(...buildDemoHandlers('')).start({ onUnhandledRequest: 'bypass', quiet: true });
  return demoConfig;
}
