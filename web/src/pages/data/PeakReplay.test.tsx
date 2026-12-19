import { screen } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

const sent = {
  state: 'sent', label: 'replay, not a test', origin: '2016-11-30', runId: 'replay-20161130-x', topic: 'ceap-dev-push-plans-test', messageId: 'm-1',
  sentAt: '2026-12-20T01:00:00Z',
  text: 'Replay, not a test: the forecast knew the data up to 30 Nov 2016 and picked 1 peak zone-hours from Thu 1 Dec 18:00 to Thu 1 Dec 18:00.',
  slots: [{ zone: '161', name: 'Midtown Center', at: '2016-12-01T18:00:00Z', forecast: 590.4, actual: 595, held: '162', heldName: 'Midtown East', heldForecast: 500, heldActual: 512 }],
  sql: 'SELECT series FROM "ds_nyc__find_forecast_replay"',
};

test('the forecast page shows a sent replay labelled as a replay, by zone name, with the test topic', async () => {
  server.use(http.get(`${API}/families/olist_orders/peak-replay`, () => HttpResponse.json(sent)));
  renderApp('/data/olist_orders/models/forecast');
  const card = await screen.findByRole('region', { name: 'Peak push replay' });
  expect(card).toHaveTextContent('Replay, not a test');
  expect(card).toHaveTextContent('Midtown Center');
  expect(card).toHaveTextContent('595');
  expect(card).toHaveTextContent('ceap-dev-push-plans-test');
  expect(card).toHaveTextContent('No rider got a push.');
  expect(card).not.toHaveTextContent('ds_nyc');
});

test('a family with no replay offers to start one from 30 Nov 2016', async () => {
  let origin = '';
  server.use(http.post(`${API}/families/olist_orders/peak-replay`, async ({ request }) => {
    origin = ((await request.json()) as { origin: string }).origin;
    return HttpResponse.json({ state: 'forecasting', label: 'replay, not a test', origin }, { status: 202 });
  }));
  renderApp('/data/olist_orders/models/forecast');
  (await screen.findByRole('button', { name: 'Start the replay' })).click();
  expect(await screen.findByText(/The forecast from 2016-11-30 is running/)).toBeInTheDocument();
  expect(origin).toBe('2016-11-30');
});
