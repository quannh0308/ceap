import { loadConfig } from './config';

test('loads config.json', async () => {
  const fetchFn = async () => new Response(JSON.stringify({ stage: 'dev' }), { status: 200 });
  expect(await loadConfig(fetchFn as typeof fetch)).toEqual({ stage: 'dev' });
});

test('fails on a missing config', async () => {
  const fetchFn = async () => new Response('', { status: 404 });
  await expect(loadConfig(fetchFn as typeof fetch)).rejects.toThrow('404');
});
