import { render } from '@testing-library/react';
import { setupServer } from 'msw/node';
import { App } from '../App';
import type { PkceDeps } from '../auth/pkce';
import type { AppConfig } from '../config';

export const API = 'http://api.test';

export const testConfig: AppConfig = {
  stage: 'test',
  apiUrl: API,
  clientId: 'client-1',
  hostedUiDomain: 'https://auth.test',
  redirectUri: 'https://web.test/callback',
};

export const server = setupServer();

export function useMockServer(): void {
  beforeAll(() => server.listen({ onUnhandledRequest: 'error' }));
  afterEach(() => server.resetHandlers());
  afterAll(() => server.close());
}

export function renderApp(path: string, options: { token?: string | null; config?: Partial<AppConfig>; deps?: PkceDeps } = {}) {
  const token = options.token === undefined ? 'id-token' : options.token;
  return render(<App config={{ ...testConfig, ...options.config }} initialToken={token} initialPath={path} deps={options.deps} />);
}
