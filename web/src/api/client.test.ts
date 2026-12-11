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

test('a 401 renews the token and retries once', async () => {
  const seen: string[] = [];
  server.use(
    http.get('http://api.test/health', ({ request }) => {
      seen.push(request.headers.get('Authorization') ?? '');
      return seen.length === 1 ? new HttpResponse(null, { status: 401 }) : HttpResponse.json({ status: 'ok' });
    }),
  );
  let renewals = 0;
  const client = createApiClient('http://api.test', () => 'old', async () => {
    renewals += 1;
    return 'new';
  });
  const { response } = await client.GET('/health');
  expect(response.status).toBe(200);
  expect(seen).toEqual(['Bearer old', 'Bearer new']);
  expect(renewals).toBe(1);
});

test('a second 401 or a failed renewal is returned as is', async () => {
  let hits = 0;
  server.use(
    http.get('http://api.test/health', () => {
      hits += 1;
      return new HttpResponse(null, { status: 401 });
    }),
  );
  expect((await createApiClient('http://api.test', () => 'old', async () => 'new').GET('/health')).response.status).toBe(401);
  expect(hits).toBe(2);
  expect((await createApiClient('http://api.test', () => 'old').GET('/health')).response.status).toBe(401);
  expect(hits).toBe(3);
});
