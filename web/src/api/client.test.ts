import { http, HttpResponse } from 'msw';
import { setupServer } from 'msw/node';
import { MAX_IN_FLIGHT, createApiClient, isFanOut, limitRequests } from './client';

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

test('keeps at most MAX_IN_FLIGHT requests open so a page does not burst past the Lambda limit', async () => {
  let open = 0;
  let peak = 0;
  server.use(
    http.get('http://api.test/datasets/:id', async ({ params }) => {
      open += 1;
      peak = Math.max(peak, open);
      await new Promise((resolve) => setTimeout(resolve, 5));
      open -= 1;
      return HttpResponse.json({ id: params.id });
    }),
  );
  const client = createApiClient('http://api.test', () => 'abc');
  const ids = Array.from({ length: 12 }, (_, i) => `d${i}`);
  const results = await Promise.all(ids.map((id) => client.GET('/datasets/{id}', { params: { path: { id } } })));
  expect(results.map((r) => (r.data as { id: string }).id)).toEqual(ids);
  expect(peak).toBeLessThanOrEqual(MAX_IN_FLIGHT);
  expect(peak).toBeGreaterThan(1);
});

test('frees the slot when a request fails', async () => {
  const send = limitRequests(async () => { throw new Error('down'); }, 1);
  await expect(send(new Request('http://api.test/a'))).rejects.toThrow('down');
  await expect(send(new Request('http://api.test/b'))).rejects.toThrow('down');
});

test('page requests go ahead of the fan-out, and one slot stays free for them', async () => {
  const order: string[] = [];
  const gates: (() => void)[] = [];
  const send = limitRequests(async (r) => {
    order.push(new URL(r.url).pathname);
    await new Promise<void>((resolve) => gates.push(resolve));
    return new Response('{}');
  }, 2, isFanOut);
  const calls = [
    send(new Request('http://api.test/datasets/a/insights')),
    send(new Request('http://api.test/datasets/b/needs')),
    send(new Request('http://api.test/datasets/c/insights')),
    send(new Request('http://api.test/programs/p')),
  ];
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(order).toEqual(['/datasets/a/insights', '/programs/p']);
  gates.shift()?.();
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(order).toEqual(['/datasets/a/insights', '/programs/p', '/datasets/b/needs']);
  while (gates.length) { gates.shift()?.(); await new Promise((resolve) => setTimeout(resolve, 0)); }
  await Promise.all(calls);
  expect(order).toHaveLength(4);
});

test('a 503 on a read is tried once more by itself', async () => {
  let hits = 0;
  server.use(
    http.get('http://api.test/health', () => {
      hits += 1;
      return hits === 1 ? new HttpResponse(null, { status: 503 }) : HttpResponse.json({ status: 'ok' });
    }),
  );
  const { response } = await createApiClient('http://api.test', () => 'abc').GET('/health');
  expect(response.status).toBe(200);
  expect(hits).toBe(2);
});

test('a second 503 is returned as is, and a write is never sent twice', async () => {
  let reads = 0;
  let writes = 0;
  server.use(
    http.get('http://api.test/health', () => { reads += 1; return new HttpResponse(null, { status: 503 }); }),
    http.post('http://api.test/datasets', () => { writes += 1; return new HttpResponse(null, { status: 503 }); }),
  );
  const client = createApiClient('http://api.test', () => 'abc');
  expect((await client.GET('/health')).response.status).toBe(503);
  await client.POST('/datasets', { body: {} as never });
  expect(reads).toBe(2);
  expect(writes).toBe(1);
});
