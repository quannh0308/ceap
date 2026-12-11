import { fireEvent, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../demo/handlers';
import { buildDemoPreview } from '../demo/runs';
import { API, renderApp, server, useMockServer } from '../test/render';
import { applyLimits, buildStatusLines } from './ActionsPage';
import { pickLatestPreview } from './PreviewPage';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

test('preview polls GET /runs/{id} until it is done and shows the totals', async () => {
  let calls = 0;
  server.use(http.get(`${API}/runs/:id`, ({ params }) => {
    calls += 1;
    const done = calls >= 2;
    return HttpResponse.json({ runId: params.id, status: done ? 'succeeded' : 'running', preview: done ? buildDemoPreview('catalog-fill') : null, error: null });
  }));
  renderApp('/programs/catalog-fill/preview', { config: { pollMs: 10 } });
  await userEvent.click(screen.getByRole('button', { name: 'Preview' }));
  expect(await screen.findByText(/412 gaps in 3000 rows/)).toBeInTheDocument();
  expect(calls).toBeGreaterThanOrEqual(2);
  expect(within(screen.getByLabelText('Chosen action')).getByText('auto_fill')).toBeInTheDocument();
  expect(screen.getByText('Estimated cost: $0.42')).toBeInTheDocument();
  expect(screen.getByText(/asks_per_owner_per_day: 98 proposed, cap 20/)).toBeInTheDocument();
  expect(screen.getByText('Holdout: about 33 subjects')).toBeInTheDocument();
  expect(screen.getByText('Gaps left alone on purpose to measure the effect.')).toBeInTheDocument();
  expect(screen.getByText(/A preview is a dry run that changes nothing/)).toBeInTheDocument();
  const sample = screen.getByRole('table', { name: 'Sample gaps' });
  expect(within(sample).getAllByRole('row')).toHaveLength(4);
  expect(sample).toHaveTextContent('22142Descriptionauto_fill');
  expect(sample).toHaveTextContent('21232Descriptionnot eligible');
});

test('a preview without a sample says so', async () => {
  server.use(http.get(`${API}/runs/:id`, ({ params }) => HttpResponse.json({ runId: params.id, status: 'succeeded', preview: { ...buildDemoPreview('catalog-fill'), sample: [] }, error: null })));
  renderApp('/programs/catalog-fill/preview');
  await userEvent.click(screen.getByRole('button', { name: 'Preview' }));
  expect(await screen.findByText('The preview has no sample gaps.')).toBeInTheDocument();
});

test('warns for each disabled executor with its reason', async () => {
  renderApp('/programs/catalog-fill/preview');
  await userEvent.click(screen.getByRole('button', { name: 'Preview' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Disabled executor: the action executor is not connected or its test call failed');
  expect(screen.getByRole('alert')).toHaveTextContent('(12 gaps)');
});

test('a failed run shows its error and a failed start too', async () => {
  server.use(http.get(`${API}/runs/:id`, ({ params }) => HttpResponse.json({ runId: params.id, status: 'failed', preview: null, error: { code: 'query_failed', message: 'gap query failed' } })));
  renderApp('/programs/catalog-fill/preview');
  await userEvent.click(screen.getByRole('button', { name: 'Preview' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('gap query failed');
  server.use(http.post(`${API}/programs/:id/preview`, () => HttpResponse.json({ code: 'conflict', message: 'a run is active', details: [] }, { status: 409 })));
  await userEvent.click(screen.getByRole('button', { name: 'Preview' }));
  expect(await screen.findByText('a run is active')).toBeInTheDocument();
});

test('the ask form sends channels and approvers and shows secretSet, never the secret', async () => {
  let sent: Record<string, unknown> = {};
  server.use(http.put(`${API}/programs/:id/actions`, async ({ request }) => {
    sent = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({ ask: { channels: { webhook: { enabled: true, reason: '', secretSet: true }, email: { enabled: false, reason: 'sender_not_verified', secretSet: false } }, approvers: ['ana'], updatedAt: '2026-12-10T09:00:00Z' } });
  }));
  renderApp('/programs/catalog-fill/actions');
  const form = await screen.findByRole('form', { name: 'ask' });
  expect(form).toHaveTextContent('Email needs a sender address verified in Amazon SES');
  expect(form).toHaveTextContent('A webhook works without it');
  await userEvent.type(screen.getByLabelText('Email from'), 'ask@example.com');
  await userEvent.type(screen.getByLabelText('Ask webhook URL'), 'https://hooks.example.com/a');
  await userEvent.type(screen.getByLabelText('Ask webhook secret'), 's3cret-value');
  await userEvent.type(screen.getByLabelText('Approvers'), 'ana, ben');
  expect(screen.getByLabelText('Ask webhook secret')).toHaveAttribute('type', 'password');
  await userEvent.click(screen.getByRole('button', { name: 'Save ask' }));
  expect(await screen.findByText('ask webhook: enabled (secret set)')).toBeInTheDocument();
  expect(screen.getByText('ask email: disabled: sender_not_verified (secret not set)')).toBeInTheDocument();
  expect(sent).toEqual({ ask: { channels: { email: { from: 'ask@example.com' }, webhook: { url: 'https://hooks.example.com/a', secret: 's3cret-value' } }, approvers: ['ana', 'ben'] } });
  expect(form.textContent).not.toContain('s3cret-value');
  expect(screen.getByLabelText('Ask webhook secret')).toHaveValue('');
});

test('the fix form shows a disabled job with its reason', async () => {
  renderApp('/programs/data-fix/actions');
  await userEvent.type(await screen.findByLabelText('Glue job'), 'other-job');
  await userEvent.click(screen.getByRole('button', { name: 'Save fix' }));
  expect(await screen.findByText('fix: disabled: job_not_allowed')).toBeInTheDocument();
});

test('the route form shows the test call result', async () => {
  renderApp('/programs/data-fix/actions');
  await userEvent.type(await screen.findByLabelText('Route webhook URL'), 'https://hooks.example.com/r');
  await userEvent.type(screen.getByLabelText('Route webhook secret'), 'abc');
  await userEvent.click(screen.getByRole('button', { name: 'Save route' }));
  expect(await screen.findByText('route: enabled (secret set)')).toBeInTheDocument();
  expect(screen.getByText('route test call: ok')).toBeInTheDocument();
});

test('the hold form sends the release webhook and hides its secret', async () => {
  let sent: unknown;
  server.use(http.put(`${API}/programs/:id/actions`, async ({ request }) => {
    sent = await request.json();
    return HttpResponse.json({ hold: { url: 'https://pay.example.com/release', enabled: true, reason: null, secretSet: true } });
  }));
  renderApp('/programs/fraud-check/actions');
  const form = await screen.findByRole('form', { name: 'hold' });
  await userEvent.type(screen.getByLabelText('Release webhook URL'), 'https://pay.example.com/release');
  await userEvent.type(screen.getByLabelText('Release webhook secret'), 'hold-secret');
  await userEvent.click(screen.getByRole('button', { name: 'Save hold' }));
  expect(await screen.findByText('hold: enabled (secret set)')).toBeInTheDocument();
  expect(sent).toEqual({ hold: { url: 'https://pay.example.com/release', secret: 'hold-secret' } });
  expect(form.textContent).not.toContain('hold-secret');
  expect(screen.getByLabelText('Release webhook secret')).toHaveValue('');
});

test('the hold form shows a refused URL from the demo handler', async () => {
  renderApp('/programs/fraud-check/actions');
  await userEvent.type(await screen.findByLabelText('Release webhook URL'), 'http://pay.example.com');
  await userEvent.click(screen.getByRole('button', { name: 'Save hold' }));
  expect(await screen.findByText('hold: disabled: invalid_executor_config (secret not set)')).toBeInTheDocument();
});

test('a failed save shows the error', async () => {
  server.use(http.put(`${API}/programs/:id/actions`, () => HttpResponse.json({ code: 'invalid_request', message: 'url must be https', details: [] }, { status: 400 })));
  renderApp('/programs/data-fix/actions');
  await userEvent.click(await screen.findByRole('button', { name: 'Save route' }));
  expect(await screen.findByText('url must be https')).toBeInTheDocument();
});

test('budget and holdout changes save a new program version', async () => {
  let spec = '';
  server.use(http.post(`${API}/programs`, async ({ request }) => {
    spec = ((await request.json()) as { specYaml: string }).specYaml;
    return HttpResponse.json({ id: 'catalog-fill', version: 2, hash: 'h', warnings: [] }, { status: 201 });
  }));
  renderApp('/programs/catalog-fill/actions');
  fireEvent.change(await screen.findByLabelText('Holdout share'), { target: { value: '0.2' } });
  fireEvent.change(screen.getByLabelText('asks_per_owner_per_day'), { target: { value: '5' } });
  await userEvent.click(screen.getByRole('button', { name: 'Save budgets and holdout' }));
  expect(await screen.findByText('Saved as version 2')).toBeInTheDocument();
  expect(spec).toContain('holdout: 0.2');
  expect(spec).toContain('asks_per_owner_per_day: 5');
});

test('connect actions shows only the kinds the program uses and an auto_fill card', async () => {
  renderApp('/programs/catalog-fill/actions');
  expect(await screen.findByRole('region', { name: 'auto_fill' })).toHaveTextContent('auto_fill needs no connection');
  expect(screen.getByRole('form', { name: 'ask' })).toBeInTheDocument();
  expect(screen.queryByRole('form', { name: 'hold' })).toBeNull();
  expect(screen.queryByRole('form', { name: 'fix' })).toBeNull();
  expect(screen.queryByRole('form', { name: 'route' })).toBeNull();
  expect(screen.getByLabelText('Ask webhook URL')).toHaveAttribute('placeholder', 'https://hooks.example.com/ask');
});

test('connect actions shows a missing program and a program without actions', async () => {
  renderApp('/programs/nope/actions');
  expect(await screen.findByRole('alert')).toHaveTextContent('program not found');
  server.use(http.get(`${API}/programs/:id`, () => HttpResponse.json({ id: 'bare', version: 1, hash: 'h', specYaml: 'program: bare\ndataset: d\nactions:\n  - kind: notify\n', gapsSql: '', datasetId: 'd', createdBy: 'x', createdAt: 'y' })));
  renderApp('/programs/bare/actions');
  expect(await screen.findByText('notify needs no connection here.')).toBeInTheDocument();
});

test('status lines and limits helpers', () => {
  expect(buildStatusLines({})).toEqual([]);
  const form = { program: 'p', dataset: 'd', holdout: 0.1 };
  expect(applyLimits(form, '', {})).toBe(form);
});

test('pickLatestPreview takes the newest dry run and ignores live runs', () => {
  const items = [
    { runId: 'old', mode: 'dry_run', status: 'succeeded', startedAt: '2026-12-10T09:00:00Z' },
    { runId: 'live', mode: 'live', status: 'succeeded', startedAt: '2026-12-10T11:00:00Z' },
    { runId: 'new', mode: 'dry_run', status: 'succeeded', startedAt: '2026-12-10T10:00:00Z' },
  ];
  expect(pickLatestPreview(items)).toBe('new');
  expect(pickLatestPreview([])).toBeNull();
});

test('the preview page shows the last finished preview without pressing Preview', async () => {
  server.use(
    http.get(`${API}/programs/catalog-fill/runs`, () =>
      HttpResponse.json({ items: [{ runId: 'r-last', mode: 'dry_run', status: 'succeeded', startedAt: '2026-12-10T09:00:00Z' }] })),
    http.get(`${API}/runs/r-last`, () =>
      HttpResponse.json({ runId: 'r-last', programId: 'catalog-fill', programVersion: 1, datasetVersion: 1, mode: 'dry_run', status: 'succeeded', runDay: '2026-12-10', startedAt: '2026-12-10T09:00:00Z', preview: buildDemoPreview('catalog-fill'), error: null })),
  );
  renderApp('/programs/catalog-fill/preview');
  expect(await screen.findByText('Preview r-last: succeeded')).toBeInTheDocument();
  expect(screen.getByRole('list', { name: 'Key numbers' })).toBeInTheDocument();
});
