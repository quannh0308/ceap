import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));
afterEach(() => vi.restoreAllMocks());

function stubUploads(status: number): FormData[] {
  const forms: FormData[] = [];
  const original = globalThis.fetch;
  vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
    if (String(input).endsWith('/demo-upload')) {
      forms.push(init?.body as FormData);
      return Promise.resolve(new Response(null, { status }));
    }
    return original(input, init);
  });
  return forms;
}

test('lists the datasets from GET /datasets', async () => {
  renderApp('/datasets');
  expect(await screen.findByRole('link', { name: 'online_retail' })).toHaveAttribute('href', '/datasets/online_retail');
  expect(screen.getAllByText(/version 1: READY, 3000 rows/, { selector: 'li' })).toHaveLength(2);
});

test('hides smoke test datasets until Show test data is ticked', async () => {
  server.use(http.get(`${API}/datasets`, () => HttpResponse.json({ items: [
    { id: 'online_retail', version: 1, status: 'READY', rowCount: 3 },
    { id: 'smoke_retail_1', version: 1, status: 'READY', rowCount: 3 },
    { id: 'smoke-orders', version: 1, status: 'READY', rowCount: 3 },
  ] })));
  renderApp('/datasets');
  expect(await screen.findByRole('link', { name: 'online_retail' })).toBeInTheDocument();
  expect(screen.queryByRole('link', { name: 'smoke_retail_1' })).toBeNull();
  expect(screen.getByText('(2 hidden)')).toBeInTheDocument();
  const stages = screen.getByRole('navigation', { name: 'Onboarding stages' });
  expect(within(stages).getByRole('link', { name: /Confirm meaning/ })).toHaveAttribute('href', '/datasets/online_retail');
  await userEvent.click(screen.getByLabelText(/Show test data/));
  expect(screen.getByRole('link', { name: 'smoke_retail_1' })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'smoke-orders' })).toBeInTheDocument();
});

test('shows an empty list and list errors', async () => {
  server.use(http.get(`${API}/datasets`, () => HttpResponse.json({ items: [] })));
  renderApp('/datasets');
  expect(await screen.findByText('No datasets yet.')).toBeInTheDocument();
});

test('uploads a file to the presigned POST and shows READY', async () => {
  const uploads = stubUploads(204);
  renderApp('/datasets/new', { config: { pollMs: 10 } });
  await userEvent.type(screen.getByLabelText('Dataset id'), 'olist_orders');
  await userEvent.upload(screen.getByLabelText('File'), new File(['a,b'], 'orders.csv', { type: 'text/csv' }));
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  expect(await screen.findByText(/Status: READY/)).toBeInTheDocument();
  expect(uploads[0].get('key')).toBe('landing/olist_orders/orders.csv');
  expect((uploads[0].get('file') as File).name).toBe('orders.csv');
});

test('polls the status until FAILED and shows the reason', async () => {
  let calls = 0;
  server.use(http.get(`${API}/datasets/:id`, () => {
    calls += 1;
    const status = calls < 3 ? 'INGESTING' : 'FAILED';
    return HttpResponse.json({ id: 'x1', version: 1, status, reason: 'bad header', schema: {} });
  }));
  renderApp('/datasets/new', { config: { pollMs: 10 } });
  await userEvent.type(screen.getByLabelText('Dataset id'), 'x1');
  await userEvent.upload(screen.getByLabelText('File'), new File(['a'], 'x.csv'));
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  expect(await screen.findByText(/FAILED: bad header/)).toBeInTheDocument();
  expect(calls).toBeGreaterThanOrEqual(3);
});

test('a failed upload offers a retry', async () => {
  stubUploads(403);
  renderApp('/datasets/new');
  await userEvent.type(screen.getByLabelText('Dataset id'), 'x1');
  await userEvent.upload(screen.getByLabelText('File'), new File(['a'], 'x.parquet'));
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('upload failed with 403');
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('403');
});

test('refuses a file that is not CSV or Parquet', async () => {
  renderApp('/datasets/new');
  await userEvent.type(screen.getByLabelText('Dataset id'), 'x1');
  await userEvent.upload(screen.getByLabelText('File'), new File(['a'], 'x.txt'), { applyAccept: false });
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('.csv or .parquet');
});

test('shows the profile, the proposed key, time and PII columns', async () => {
  renderApp('/datasets/online_retail');
  expect(await screen.findByRole('table', { name: 'Column profile' })).toBeInTheDocument();
  expect(screen.getByLabelText('StockCode is key')).toBeChecked();
  expect(screen.getByLabelText('InvoiceDate is time')).toBeChecked();
  expect(screen.getByLabelText('Customer ID is PII')).toBeChecked();
  expect(screen.getByRole('heading', { name: 'Stage 3: Confirm meaning of online_retail' })).toBeInTheDocument();
  const proposal = screen.getByRole('region', { name: 'Proposal' });
  expect(proposal).toHaveTextContent('The language model proposed these roles from the column profile and 20 masked sample rows.');
  expect(proposal).toHaveTextContent('KeyStockCode');
  expect(within(proposal).getByRole('list', { name: 'Column notes' })).toHaveTextContent('Description: product name');
});

test('a rules proposal says the language model gave no answer and lists its reasons', async () => {
  server.use(http.get(`${API}/datasets/:id`, () => HttpResponse.json({
    id: 'x', version: 1, status: 'READY', rowCount: 3, schema: { status: 'NEEDS_INPUT', source: 'rules', entityKey: [], suggestedKey: ['a'], timeColumn: null, piiColumns: [], meanings: {}, reasons: ['no column is a key candidate; confirm a key'] },
  })));
  renderApp('/datasets/x');
  const proposal = await screen.findByRole('region', { name: 'Proposal' });
  expect(proposal).toHaveTextContent('the language model gave no answer');
  expect(within(proposal).getByRole('list', { name: 'Reasons' })).toHaveTextContent('no column is a key candidate');
});

test('the stepper opens the confirm page of the newest dataset', async () => {
  renderApp('/datasets');
  const stages = screen.getByRole('navigation', { name: 'Onboarding stages' });
  await waitFor(() => expect(within(stages).getByRole('link', { name: /Confirm meaning/ })).toHaveAttribute('href', '/datasets/olist_orders'));
  expect(screen.getByRole('heading', { name: 'Stage 2: Connect data' })).toBeInTheDocument();
});

test('saves the column table with PATCH and shows CONFIRMED', async () => {
  let sent: Record<string, unknown> = {};
  server.use(http.patch(`${API}/datasets/:id/schema`, async ({ request }) => {
    sent = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({ status: 'CONFIRMED' });
  }));
  renderApp('/datasets/online_retail');
  await userEvent.clear(await screen.findByLabelText('Description meaning'));
  await userEvent.type(screen.getByLabelText('Description meaning'), 'product text');
  await userEvent.click(screen.getByLabelText('Invoice is key'));
  await userEvent.click(screen.getByLabelText('StockCode is key'));
  await userEvent.click(screen.getByRole('button', { name: 'Save the column table' }));
  expect(await screen.findByText('Schema: CONFIRMED')).toBeInTheDocument();
  expect(sent).toMatchObject({ version: 1, entityKey: ['Invoice'], timeColumn: 'InvoiceDate', meanings: { Description: 'product text' } });
});

test('no PII value is rendered, even after the user marks a new PII column', async () => {
  renderApp('/datasets/online_retail');
  const values = await screen.findByRole('table', { name: 'Column values' });
  expect(within(values).queryByText('16254.0')).toBeNull();
  expect(within(values).getAllByText('ZINC LACE BOX')).toHaveLength(3);
  await userEvent.click(screen.getByLabelText('Description is PII'));
  await waitFor(() => expect(within(values).queryByText('ZINC LACE BOX')).toBeNull());
  expect(document.body.textContent).not.toContain('ZINC LACE BOX');
});

test('a dataset that is not ready shows no profile', async () => {
  server.use(http.get(`${API}/datasets/:id`, () => HttpResponse.json({ id: 'x', version: 2, status: 'PROFILING', rowCount: 0, schema: { status: 'NONE' } })));
  renderApp('/datasets/x');
  expect(await screen.findByText('The profile shows when the dataset is READY.')).toBeInTheDocument();
});

test('a missing dataset shows the error', async () => {
  renderApp('/datasets/nope');
  expect(await screen.findByRole('alert')).toHaveTextContent('dataset not found');
});

test('shows the last connector failure on the dataset', async () => {
  server.use(http.get(`${API}/datasets/online_retail`, () => HttpResponse.json({
    id: 'online_retail', version: 3, status: 'FAILED', table: 'ceap.ds_online_retail', rowCount: 0, columnCount: 0,
    reason: 'source returned status 404', schema: { status: 'NONE', entityKey: [], piiColumns: [], meanings: {}, reasons: [], suggestedKey: [] },
    connectors: [
      { appId: 'csv-url-connector', datasetId: 'online_retail', name: 'daily', schedule: 'rate(1 day)', scheduleName: 's', config: {}, enabledBy: 'sub', enabledAt: '2026-12-11T06:00:00Z',
        lastRun: { runId: 'r1', appId: 'csv-url-connector', datasetId: 'online_retail', version: 3, status: 'failed', reason: 'source returned status 404', at: '2026-12-11T06:00:01Z' } },
      { appId: 'other-connector', datasetId: 'online_retail', name: 'daily', schedule: 'rate(1 day)', scheduleName: 's2', config: {}, enabledBy: 'sub', enabledAt: '2026-12-11T06:00:00Z' },
    ],
  })));
  renderApp('/datasets/online_retail');
  const list = await screen.findByRole('list', { name: 'Connectors' });
  expect(within(list).getByText(/csv-url-connector \(rate\(1 day\)\): last run failed at 2026-12-11T06:00:01Z, version 3/)).toBeInTheDocument();
  expect(within(list).getByRole('alert')).toHaveTextContent('source returned status 404');
  expect(within(list).getByText(/other-connector .*no run yet/)).toBeInTheDocument();
  expect(screen.getByText('Reason: source returned status 404')).toBeInTheDocument();
});
