import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import fc from 'fast-check';
import { delay, http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState, type DemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { charts } from '../test/echarts';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describePersonal, describeSource, exampleValue, HIDDEN, listColumns, sourceName } from './DatasetColumns';
import { describeBytes, describeFound, groupUsers, sortBySize } from './DataPage';
import { pickRefresh } from './DatasetPage';
import { nameFromFile } from './UploadPage';

useMockServer();
let state: DemoState;
beforeEach(() => {
  state = createDemoState();
  server.use(...buildDemoHandlers(API, state));
});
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

test('the data page lists datasets with rows, status, updated and users', async () => {
  const { container } = renderApp('/data');
  const name = await screen.findByRole('link', { name: 'Online retail' });
  const row = name.closest('tr') as HTMLElement;
  expect(row).toHaveTextContent('3,000');
  expect(row).toHaveTextContent('Needs your check');
  expect(row).toHaveTextContent('Catalog fill');
  expect(within(row).getByRole('time')).toHaveAttribute('datetime', '2026-12-10T08:00:00Z');
  await expectNoSeriousIssues(container);
});

test('test data and failed loads sit in a closed Test data group, each row says what CEAP found, and an empty list says what to do', async () => {
  const at = '2026-12-10T08:00:00Z';
  server.use(http.get(`${API}/datasets`, () => HttpResponse.json({ items: [
    { id: 'smoke_x', version: 1, status: 'READY', rowCount: 1, updatedAt: at },
    { id: 'upload_abort', version: 1, status: 'FAILED', rowCount: 0, updatedAt: at, note: 'The load failed: add the file again.' },
    { id: 'cube_taxi_probe', version: 2, status: 'READY', rowCount: 9, updatedAt: at },
    { id: 'tlc_yellow', version: 2, status: 'READY', rowCount: 9, updatedAt: at },
    { id: 'orders', version: 1, status: 'READY', rowCount: 2, updatedAt: at, note: 'Orders rose 4% in May.' },
  ] })));
  renderApp('/data');
  const orders = await screen.findByRole('link', { name: 'Orders' });
  expect(orders.closest('tr')).toHaveTextContent('Orders rose 4% in May.');
  expect(screen.queryByText('No program yet')).not.toBeInTheDocument();
  const group = screen.getByText('Test data (3)').closest('details');
  expect(group?.open).toBe(false);
  expect(within(group as HTMLElement).getByRole('link', { name: 'Cube taxi probe' })).toBeInTheDocument();
  expect(within(group as HTMLElement).queryByRole('link', { name: 'TLC yellow' })).toBeNull();
  expect(within(group as HTMLElement).getByText('The load failed: add the file again.')).toBeInTheDocument();
  server.use(http.get(`${API}/datasets`, () => HttpResponse.json({ items: [] })));
  renderApp('/data');
  expect(await screen.findByText('No data yet')).toBeInTheDocument();
});

test('a reading CEAP accepted on its own says so and can still be checked', async () => {
  const d = state.datasets.online_retail;
  d.schema = { ...d.schema, status: 'CONFIRMED', confirmedBy: 'ceap', confirmedAt: '2026-12-10T09:05:00Z' };
  renderApp('/data/online_retail?tab=columns');
  expect(await screen.findByText(/Read by CEAP, not yet confirmed\. CEAP was sure of this reading/)).toBeInTheDocument();
  expect(screen.getAllByText('Read by CEAP, not yet confirmed').length).toBeGreaterThan(0);
  await userEvent.click(screen.getByRole('button', { name: 'Check and confirm' }));
  expect(await screen.findByRole('button', { name: 'Confirm the meanings' })).toBeInTheDocument();
});

test('a proposed dataset shows its meanings, editable roles and Confirm', async () => {
  renderApp('/data/online_retail?tab=columns');
  expect(await screen.findByText(/A language model suggested these meanings/)).toBeInTheDocument();
  const roles = await screen.findByRole('group', { name: 'Roles of StockCode' });
  expect(within(roles).getByRole('button', { name: 'Key' })).toHaveAttribute('aria-pressed', 'true');
  await userEvent.click(within(screen.getByRole('group', { name: 'Roles of Invoice' })).getByRole('button', { name: 'Key' }));
  await userEvent.click(within(screen.getByRole('group', { name: 'Roles of InvoiceDate' })).getByRole('button', { name: 'Time' }));
  await userEvent.clear(screen.getByLabelText('Meaning of Description'));
  await userEvent.type(screen.getByLabelText('Meaning of Description'), 'product text');
  await userEvent.click(screen.getByRole('button', { name: 'Confirm the meanings' }));
  expect(await screen.findByText(/Meanings confirmed on Dec 10\. Open a row for its chart and detail\./)).toBeInTheDocument();
  expect(state.datasets.online_retail.schema).toMatchObject({ entityKey: ['StockCode', 'Invoice'], timeColumn: '', meanings: { Description: 'product text' } });
  await userEvent.click(screen.getByRole('button', { name: 'Edit' }));
  expect(screen.getByRole('button', { name: 'Confirm the meanings' })).toBeInTheDocument();
});

test('no personal value is shown, even after a column is marked personal', async () => {
  renderApp('/data/online_retail?tab=columns');
  expect((await screen.findAllByText('ZINC LACE BOX')).length).toBeGreaterThan(0);
  await userEvent.click(within(screen.getByRole('group', { name: 'Roles of Description' })).getByRole('button', { name: 'Personal data' }));
  expect(document.body.textContent).not.toContain('ZINC LACE BOX');
  expect(screen.getAllByText(HIDDEN).length).toBeGreaterThan(1);
});

test('the overview shows sample values, the full explanation and connector state', async () => {
  state.datasets.online_retail.schema.reasons = ['word '.repeat(60).trim()];
  state.datasets.online_retail.connectors = [{ appId: 'csv-url-connector', datasetId: 'online_retail', name: 'daily', schedule: 'rate(1 day)', scheduleName: 's', config: {}, enabledBy: 'a', enabledAt: 'b', lastRun: { runId: 'r', appId: 'csv-url-connector', datasetId: 'online_retail', version: 2, status: 'failed', reason: 'x', at: 'c' } }];
  renderApp('/data/online_retail/details/tables');
  expect(await screen.findByRole('heading', { name: 'Online retail' })).toBeInTheDocument();
  expect((await screen.findAllByText(/120 different values/)).length).toBe(6);
  await userEvent.click(screen.getByRole('button', { name: 'Show more' }));
  expect(screen.getByRole('button', { name: 'Show less' })).toBeInTheDocument();
  expect(screen.getByText(/Updated by CSV URL connector on a schedule. Last update failed./)).toBeInTheDocument();
  expect(screen.queryByText(/[A-Z]{4,}/, { selector: '.chip' })).not.toBeInTheDocument();
});

test('a queued or running connector update shows and the page keeps refreshing', async () => {
  const run = { runId: 'r', appId: 'csv-url-connector', datasetId: 'online_retail', version: 0, reason: '', at: 'c' };
  const connector = { appId: 'csv-url-connector', datasetId: 'online_retail', name: 'daily', schedule: 'rate(1 day)', scheduleName: 's', config: {}, enabledBy: 'a', enabledAt: 'b', lastRun: { ...run, status: 'running' as const } };
  state.datasets.online_retail.connectors = [connector];
  renderApp('/data/online_retail/details/tables');
  expect(await screen.findByText(/An update is running now. This page refreshes until it ends./)).toBeInTheDocument();
  expect(pickRefresh(state.datasets.online_retail)).toBe(5000);
  connector.lastRun = { ...run, status: 'queued' } as never;
  expect(pickRefresh(state.datasets.online_retail)).toBe(5000);
  connector.lastRun = { ...run, status: 'uploaded' } as never;
  expect(pickRefresh(state.datasets.online_retail)).toBe(false);
  expect(pickRefresh(undefined)).toBe(false);
});

test('the overview says what the data is and charts every column', async () => {
  const { container } = renderApp('/data/online_retail/details/tables');
  expect(await screen.findByText(/3,000 sales lines of an online shop/)).toBeInTheDocument();
  const roles = screen.getByLabelText('Column roles');
  expect(within(roles).getByText(/^One per /)).toBeInTheDocument();
  expect(within(roles).getByText(/^Dated by /)).toBeInTheDocument();
  expect(within(roles).getByText(/^Hidden, personal: /)).toBeInTheDocument();
  const spread = await screen.findByRole('table', { name: 'Rows of Quantity by range' });
  expect(within(spread).getByRole('row', { name: 'Below 1 61' })).toBeInTheDocument();
  expect(within(spread).getByRole('row', { name: 'Above 48 57' })).toBeInTheDocument();
  expect(screen.getByText('61 below 1 and 57 above 48, in grey.')).toBeInTheDocument();
  expect(within(screen.getByRole('table', { name: 'Rows of InvoiceDate by month' })).getByRole('row', { name: '2010-12 3,000' })).toBeInTheDocument();
  expect(screen.getByRole('table', { name: 'Most common values of StockCode' })).toHaveTextContent('22142');
  expect(screen.getByText('Personal data: values are not shown.')).toBeInTheDocument();
  expect(screen.getAllByText('0% empty').length).toBe(6);
  expect(screen.getByText('Every column is filled in every row.')).toBeInTheDocument();
  expect(charts).toHaveLength(6);
  expect(charts.map((c) => (c.options[0].aria as { label: { description: string } }).label.description)).toContain('Spread of Quantity from 1 to 48');
  await expectNoSeriousIssues(container);
});

test('without a summary the card builds one from the roles', async () => {
  state.datasets.online_retail.schema.summary = null;
  renderApp('/data/online_retail/details/tables');
  expect(await screen.findByText('3,000 rows, one subject per StockCode, dated by InvoiceDate.')).toBeInTheDocument();
});

test('a dataset still loading, failed or missing says so', async () => {
  server.use(http.get(`${API}/datasets/x`, () => HttpResponse.json({ ...state.datasets.online_retail, id: 'x', status: 'PROFILING' })));
  renderApp('/data/x/details/tables');
  expect(await screen.findByText(/CEAP is still reading this file: reading the columns/)).toBeInTheDocument();
  server.use(http.get(`${API}/datasets/y`, () => HttpResponse.json({ ...state.datasets.online_retail, id: 'y', status: 'FAILED', reason: 'bad header' })));
  renderApp('/data/y/details/tables');
  expect(await screen.findByText('Loading failed: bad header')).toBeInTheDocument();
  renderApp('/datasets/nope');
  expect(await screen.findByText(/Not found. CEAP has no such object, or it belongs to a unit outside your reach/)).toBeInTheDocument();
});

test('upload names the dataset from the file and says what happens next', async () => {
  const uploads = stubUploads(204);
  renderApp('/data/new', { config: { pollMs: 10 } });
  expect(screen.getByText(/A file over 1 GB goes up in parts/)).toBeInTheDocument();
  expect(screen.getByText(/It reads each column and suggests what it means/)).toBeInTheDocument();
  await userEvent.upload(screen.getByLabelText('File (.csv or .parquet)'), new File(['a,b'], 'Orders 2027.csv', { type: 'text/csv' }));
  expect(screen.getByLabelText(/Name in CEAP/)).toHaveValue('orders_2027');
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  expect(await screen.findByRole('link', { name: 'Check the columns' })).toHaveAttribute('href', '/data/orders_2027?tab=columns');
  expect(uploads[0].get('key')).toBe('landing/orders_2027/Orders 2027.csv');
});

test('upload shows a failed load, a failed upload with retry, and a wrong file', async () => {
  server.use(http.get(`${API}/datasets/:id`, () => HttpResponse.json({ ...state.datasets.online_retail, status: 'FAILED', reason: 'bad header' })));
  renderApp('/data/new', { config: { pollMs: 10 } });
  await userEvent.upload(screen.getByLabelText('File (.csv or .parquet)'), new File(['a'], 'x1.csv'));
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  expect(await screen.findByText('Loading failed: bad header')).toBeInTheDocument();
  stubUploads(403);
  renderApp('/data/new');
  await userEvent.upload(screen.getAllByLabelText('File (.csv or .parquet)').at(-1) as HTMLElement, new File(['a'], 'x.txt'), { applyAccept: false });
  await userEvent.click(screen.getAllByRole('button', { name: 'Upload' }).at(-1) as HTMLElement);
  expect(await screen.findByText(/Choose a \.csv or \.parquet file/)).toBeInTheDocument();
});

function serveParts(hang = false) {
  const multipart = { uploadId: 'up', key: 'uploads/trips/1/trips.csv', size: 3, partSize: 1, partCount: 3 };
  const done: unknown[] = [];
  server.use(
    http.post(`${API}/datasets`, () => HttpResponse.json({ id: 'trips', version: 1, status: 'PENDING_UPLOAD', multipart }, { status: 201 })),
    http.post(`${API}/datasets/trips/upload/parts`, async ({ request }) => {
      const { partNumbers } = (await request.json()) as { partNumbers: number[] };
      return HttpResponse.json({ urls: partNumbers.map((part) => ({ part, url: `https://s3.test/part?n=${part}` })), expiresAt: '2099-01-01T00:00:00Z' });
    }),
    http.put('https://s3.test/part', async ({ request }) => {
      if (hang) await delay('infinite');
      return new HttpResponse(null, { headers: { ETag: `"e${new URL(request.url).searchParams.get('n')}"` } });
    }),
    http.post(`${API}/datasets/trips/upload/complete`, async ({ request }) => { done.push(await request.json()); return HttpResponse.json({ id: 'trips', version: 1, status: 'PENDING_UPLOAD' }, { status: 202 }); }),
    http.delete(`${API}/datasets/trips/upload`, ({ request }) => { done.push(new URL(request.url).search); return new HttpResponse(null, { status: 204 }); }),
  );
  return done;
}

test('a file over 1 GB goes up in parts and completes', async () => {
  const done = serveParts();
  renderApp('/data/new', { config: { pollMs: 10 } });
  await userEvent.upload(screen.getByLabelText('File (.csv or .parquet)'), new File(['abc'], 'trips.csv'));
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  await screen.findByText(/Uploaded\.|The file is ready/);
  expect(done).toEqual([{ version: 1, parts: [{ part: 1, etag: '"e1"' }, { part: 2, etag: '"e2"' }, { part: 3, etag: '"e3"' }] }]);
});

test('an upload in parts shows its progress and can be cancelled', async () => {
  const done = serveParts(true);
  renderApp('/data/new');
  await userEvent.upload(screen.getByLabelText('File (.csv or .parquet)'), new File(['abc'], 'trips.csv'));
  await userEvent.click(screen.getByRole('button', { name: 'Upload' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Cancel upload' }));
  expect(await screen.findByText('The upload is cancelled. Nothing was kept.')).toBeInTheDocument();
  expect(done).toEqual(['?version=1']);
});

test('helpers', () => {
  expect(nameFromFile('2027 Orders.CSV')).toBe('orders');
  expect(nameFromFile('x.csv')).toBe('data_x');
  fc.assert(fc.property(fc.string({ minLength: 1, maxLength: 60 }), (n) => /^[a-z][a-z0-9_]{1,39}$/.test(nameFromFile(`${n}.csv`))));
  expect(groupUsers([{ id: 'a', dataset: 'd' }, { id: 'b', dataset: 'd' }]).get('d')).toEqual(['a', 'b']);
  expect(describeSource('previous')).toMatch(/last version/);
  expect(describeSource(null)).toMatch(/Simple rules/);
  expect(exampleValue(undefined)).toBe('');
  expect(listColumns(state.datasets.online_retail, [])).toEqual(['StockCode', 'Description']);
});

test('the full retail data shows one row per column, and a row opens its chart and detail', async () => {
  const { container } = renderApp('/data/online_retail_full/details/columns');
  const rows = await screen.findByRole('list', { name: 'Columns' });
  expect(await within(rows).findByText('22.8% empty')).toBeInTheDocument();
  expect(within(rows).getAllByText(/% empty$/)).toHaveLength(8);
  expect(charts).toHaveLength(0);
  await userEvent.click(within(rows).getByText('Invoice date'));
  expect(await screen.findByText('604 days with rows, 2009-12-01 to 2011-12-09.')).toBeInTheDocument();
  await userEvent.click(within(rows).getByText('Customer ID'));
  expect(await within(rows).findByText('Personal data: values are not shown.')).toBeInTheDocument();
  expect(screen.queryByRole('table', { name: /customer_id/ })).not.toBeInTheDocument();
  expect(charts).toHaveLength(1);
  expect(screen.getByRole('navigation', { name: 'On this page' })).toHaveTextContent('Built-in checks');
  await expectNoSeriousIssues(container);
});

test('a disabled default app says which cards are gone and links to the App Store', async () => {
  server.use(http.get(`${API}/apps`, () => HttpResponse.json({ items: [
    { id: 'data-insights', version: '1.0.0', publisher: 'ceap', summary: 's', runtime: 'declarative', provides: {}, installedByDefault: true, disabled: true },
    { id: 'anomaly-watch', version: '1.0.0', publisher: 'ceap', summary: 's', runtime: 'declarative', provides: {}, installedByDefault: true, disabled: true },
    { id: 'catalog-fill', version: '1.0.0', publisher: 'ceap', summary: 's', runtime: 'declarative', provides: {}, disabled: true },
  ] })));
  const { container } = renderApp('/data/online_retail_full/details/tables');
  expect(await screen.findByText(/Data insights is turned off, so CEAP no longer shows the column charts and the built-in checks .* on Columns and checks/)).toBeInTheDocument();
  expect(screen.getByText(/Anomaly watch is turned off/)).toBeInTheDocument();
  const links = screen.getAllByRole('link', { name: 'Open the app' });
  expect(links.map((l) => l.getAttribute('href'))).toEqual(['/apps/data-insights', '/apps/anomaly-watch']);
  expect(screen.queryByRole('table', { name: 'Filled and empty values per column' })).not.toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('a personal column shows its source name, the kind CEAP found and why, never a value', async () => {
  expect(sourceName('ho_ten__h')).toBe('ho_ten');
  expect(sourceName('branch')).toBe('branch');
  const found = { column: 'customer_id', kind: 'phone', normaliser: 'phone@1', reason: '99% of 2000 sampled values are phone numbers' };
  expect(describePersonal(found)).toBe('Personal data, phone number (99% of 2000 sampled values are phone numbers). CEAP keeps only a hash.');
  const d = createDemoState().datasets.olist_orders;
  server.use(http.get(`${API}/datasets/olist_orders`, () => HttpResponse.json({ ...d, schema: { ...d.schema, personal: [found] } })));
  renderApp('/data/olist_orders/details/columns');
  const row = (await screen.findByText(/Personal data, phone number/)).closest('tr') as HTMLElement;
  expect(row).toHaveTextContent('customer_id');
  expect(row).toHaveTextContent(HIDDEN);
});

test('a table read through a grant says its personal columns are not shown', async () => {
  const d = createDemoState().datasets.olist_orders;
  server.use(http.get(`${API}/datasets/olist_orders`, () => HttpResponse.json({ ...d, schema: { ...d.schema, personal: undefined }, personalHidden: true })));
  renderApp('/data/olist_orders/details/columns');
  expect(await screen.findByText('Your unit reads this table through a grant, so which columns hold personal data is not shown.')).toBeInTheDocument();
  expect(screen.queryByText(/Personal data, /)).not.toBeInTheDocument();
});

test('the Data list shows size and copies when CEAP knows them, sorts by size and never names a program', () => {
  const row = (id: string, rowCount: number, extra = {}) => ({ id, version: 1, status: 'READY' as const, rowCount, updatedAt: '2026-12-01T00:00:00Z', ...extra });
  expect(describeBytes(undefined)).toBe('–');
  expect(describeBytes(12_390_000_000)).toBe('12.4 GB');
  expect(describeFound(row('slice', 9, { note: 'Rides fell.' }))).toBe('Rides fell.');
  expect(describeFound(row('slice', 9, { note: 'Rides fell.', copyOf: 'nyc_yellow' }))).toBe('A copy of NYC yellow. Rides fell.');
  expect(describeFound(row('slice', 9), ['s50m-plain-people-route'])).not.toMatch(/Used by/);
  expect(describeFound(row('slice', 9, { note: 'Rides fell.' }), ['catalog-fill'])).toBe('Rides fell. Used by Catalog fill.');
  expect(sortBySize([row('a', 5), row('b', 9, { bytes: 10 }), row('c', 50)]).map((r) => r.id)).toEqual(['b', 'c', 'a']);
});
