import { setupWorker } from 'msw/browser';
import type { AppConfig } from '../config';
import { buildDemoHandlers, createDemoState } from './handlers';
import { seedDemoRuns } from './runs';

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
  const state = seedDemoRuns(createDemoState());
  await setupWorker(...buildDemoHandlers('', state)).start({ onUnhandledRequest: 'bypass', quiet: true });
  return demoConfig;
}
