import { screen } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeResult } from './ModelPage';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

const forecast = {
  id: 'olist_orders', finder: 'forecast', title: 'Forecast', version: 2,
  judge: { name: 'wape_gain', value: 0.2316, bar: 0.1, passed: true },
  check: 'The check: the gain over "same as last week" on past weeks is 23.2%; the bar is 10.0%. It passed, so the result shows on the Summary.',
  found: [{ text: 'Midtown East (Manhattan), Tue 3 Jan 2017 18:00: 797 rides expected (80% range 662 to 892); the same time last week had 750.' }],
  sql: 'SELECT measure FROM "ds_olist_orders__find_forecast"', older: [1],
  runs: [{ finder: 'forecast', version: 2, runId: 'i5', state: 'succeeded', endedAt: '2026-12-19T19:02:20Z', judge: { name: 'wape_gain', value: 0.23, bar: 0.1, passed: true } }],
};

const segments = {
  id: 'olist_orders', finder: 'segments', title: 'Groups', version: 2, found: [],
  judge: { name: 'ari', value: 0.772, bar: 0.8, passed: false },
  hidden: 'Not shown on the Summary: group stability (the same groups when the data is split) is 0.77, under the bar of 0.80.', runs: [], older: [],
};

function serve(page: object) {
  server.use(
    http.get(`${API}/families/olist_orders/models/:finder`, () => HttpResponse.json(page)),
    http.get(`${API}/families/olist_orders/understood`, () => HttpResponse.json({ id: 'olist_orders', name: 'NYC yellow taxi', lanes: [], engineer: false })),
    http.post(`${API}/families/olist_orders/models/forecast/runs`, () => HttpResponse.json({ finder: 'forecast', version: 1, state: 'starting', reason: 'The models start on version 1 now.' }, { status: 202 })),
  );
}

test('the model page shows what the forecast found by zone name, its check, its runs and no query in the customer view', async () => {
  serve(forecast);
  renderApp('/data/olist_orders/models/forecast');
  expect(await screen.findByText(/Midtown East \(Manhattan\), Tue 3 Jan 2017 18:00/)).toBeInTheDocument();
  expect(screen.getByText(/the bar is 10.0%/)).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'Runs' })).toHaveTextContent('Ran');
  expect(document.body.textContent).not.toContain('ds_olist_orders');
  screen.getByRole('button', { name: 'Run for an older version' }).click();
  expect(await screen.findByText('The models start on version 1 now.')).toBeInTheDocument();
});

test('a result its check did not pass is hidden and says why', async () => {
  serve(segments);
  renderApp('/data/olist_orders/models/segments');
  expect(await screen.findByText(/under the bar of 0.80/)).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'What it found' })).toHaveTextContent('Not shown');
});

test('a model that passed its check but found nothing says so instead of Shown', () => {
  const page = { id: 'tlc_slice', finder: 'changes' as const, title: 'What changed', version: 2, found: [], runs: [], older: [], judge: { name: 'move', value: 0, bar: 1, passed: true } };
  expect(describeResult(page)).toEqual({ tone: 'neutral', label: 'Nothing found' });
  expect(describeResult({ ...page, found: [{ text: 'Rides fell 11.2%' }] }).label).toBe('Shown');
});

test('a model page whose read fails says it could not load, never that it is not built, and Try again loads it', async () => {
  let reads = 0;
  serve(forecast);
  server.use(http.get(`${API}/families/olist_orders/models/:finder`, () => {
    reads += 1;
    return reads <= 2 ? new HttpResponse(null, { status: 503 }) : HttpResponse.json(forecast);
  }));
  renderApp('/data/olist_orders/models/forecast');
  expect(await screen.findByText('The model page could not load', {}, { timeout: 4000 })).toBeInTheDocument();
  expect(reads).toBe(2);
  expect(document.body.textContent).not.toMatch(/not built|not ready yet/);
  screen.getByRole('button', { name: 'Try again' }).click();
  expect(await screen.findByText(/Midtown East \(Manhattan\), Tue 3 Jan 2017 18:00/)).toBeInTheDocument();
});

test('one 503 on a model page is tried again by itself', async () => {
  let reads = 0;
  serve(forecast);
  server.use(http.get(`${API}/families/olist_orders/models/:finder`, () => {
    reads += 1;
    return reads === 1 ? new HttpResponse(null, { status: 503 }) : HttpResponse.json(forecast);
  }));
  renderApp('/data/olist_orders/models/forecast');
  expect(await screen.findByText(/Midtown East \(Manhattan\), Tue 3 Jan 2017 18:00/, {}, { timeout: 4000 })).toBeInTheDocument();
  expect(reads).toBe(2);
});
