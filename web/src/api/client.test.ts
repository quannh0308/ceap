import { http, HttpResponse } from 'msw';
import { setupServer } from 'msw/node';
import { createApiClient } from './client';

const server = setupServer();
beforeAll(() => server.listen({ onUnhandledRequest: 'error' }));
afterAll(() => server.close());

test('sends the bearer token when one is set', async () => {
  let seen = '';
  server.use(
    http.get('http://api.test/health', ({ request }) => {
      seen = request.headers.get('Authorization') ?? '';
      return HttpResponse.json({ status: 'ok' });
    }),
  );
  const client = createApiClient('http://api.test', () => 'abc');
  await client.GET('/health');
  expect(seen).toBe('Bearer abc');
});

test('sends no header without a token', async () => {
  let seen: string | null = 'x';
  server.use(
    http.get('http://api.test/health', ({ request }) => {
      seen = request.headers.get('Authorization');
      return HttpResponse.json({ status: 'ok' });
    }),
  );
  await createApiClient('http://api.test', () => null).GET('/health');
  expect(seen).toBeNull();
});
