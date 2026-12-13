import { buildTraceUrl, loadConfig } from './config';

test('loads config.json', async () => {
  const fetchFn = async () => new Response(JSON.stringify({ stage: 'dev' }), { status: 200 });
  expect(await loadConfig(fetchFn as typeof fetch)).toEqual({ stage: 'dev' });
});

test('fails on a missing config', async () => {
  const fetchFn = async () => new Response('', { status: 404 });
  await expect(loadConfig(fetchFn as typeof fetch)).rejects.toThrow('404');
});

test('buildTraceUrl points at the run execution, or nothing without config', () => {
  const url = buildTraceUrl({ region: 'us-east-1', runMachineArn: 'arn:aws:states:us-east-1:111122223333:stateMachine:ceap-dev-run' }, 'R1');
  expect(url).toContain('us-east-1.console.aws.amazon.com/states');
  expect(decodeURIComponent(url ?? '')).toContain('arn:aws:states:us-east-1:111122223333:execution:ceap-dev-run:R1');
  expect(buildTraceUrl({}, 'R1')).toBeUndefined();
});
