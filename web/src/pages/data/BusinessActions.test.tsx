import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { components } from '../../api/schema';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { http, HttpResponse } from 'msw';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { GuidanceDetail, StartedTest, zoneWords } from './BusinessActions';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('Actions shows business actions first, under their goal, and the data requests below them', async () => {
  renderApp('/data/olist_orders/actions');
  const business = await screen.findByRole('list', { name: 'Business actions' });
  const card = within(business).getAllByRole('listitem')[0];
  expect(card).toHaveTextContent('1 of 1 · Plan');
  expect(card).toHaveTextContent('Plan cash by the type that moves the most money');
  expect(card).toHaveTextContent('Goalknow where the money moves');
  expect(card).toHaveTextContent('Effect unknown, needs a test.');
  expect(within(card).getByText('Effect unknown')).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'Who CEAP can ask' })).toHaveTextContent('through the Route action, with a holdout');
  const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent);
  expect(headings.indexOf('Business actions')).toBeLessThan(headings.indexOf('Data requests and status columns'));
});

test('with no business action, the suggested check of the brief shows under Business actions and opens its Why panel', async () => {
  const watch = { id: 'watch-late-orders', kind: 'check', by: 'source', title: 'Watch open orders at risk of a bad review', why: 'All 52 open orders are watched.', count: 52, unit: 'orders', rank: 1, state: 'suggested' };
  const status = { id: 'status-columns', kind: 'status_columns', by: 'ceap', title: 'Write status columns on every order (99,441)', why: 'Flags.', count: 99441, unit: 'orders', rank: 2, state: 'suggested' };
  server.use(
    http.get(`${API}/datasets/:id/proposals`, () => HttpResponse.json({ id: 'olist_orders', mode: 'data_only', proposals: [], business: [] })),
    http.get(`${API}/datasets/:id/actions`, () => HttpResponse.json({ id: 'olist_orders', actions: [watch, status] })),
  );
  renderApp('/data/olist_orders/actions');
  const steps = await screen.findByRole('list', { name: 'Steps for your goal' });
  expect(screen.queryByText(/No business action yet/)).toBeNull();
  expect(within(steps).getAllByRole('listitem')).toHaveLength(1);
  await userEvent.click(within(steps).getByRole('link', { name: 'Watch open orders at risk of a bad review' }));
  expect(await screen.findByRole('region', { name: 'Why this action' })).toHaveTextContent('Why: Watch open orders at risk of a bad review');
});

type GuidancePlan = components['schemas']['GuidancePlan'];

function plan(passed: boolean): GuidancePlan {
  return {
    kind: 'guidance', executor: 'route', goal: 'more rides per hour', metric: 'rides per weekday hour', message: 'Busy here now: riders are waiting in these zones.',
    schedule: 'once a day at 06:00 UTC', hours: 'weekdays 7:00 to 18:59', share: 0.5, seed: 'nyc/2', from: '2016-08-08', to: '2016-12-25',
    pairs: [{ treated: '161', held: '237', rides: 9000, heldRides: 9500, speed: 8.1, heldSpeed: 8.4 }],
    power: { weeks: 8, pairs: 15, sdPct: 2.1, mdePct: passed ? 1.8 : 6.2, targetPct: 5, duration: 4, needWeeks: passed ? 4 : 9, passed, text: '' },
    replay: { label: 'replay, not a test', strength: 'observed', from: '2016-06-06', to: '2016-07-03', weeks: 4, pairs: 15, effectPct: 0.3, lowPct: -1.1, highPct: 1.7,
      perPair: [0.3], halfHigh: 2.0, stopped: false, text: 'Replay, not a test: pairs picked on 2016-01 to 2016-05, 2016-06 read as after.' },
    newData: 'A test needs new data: the data ends 2016-12-31, and the test reads only rows dated after its start.', sql: '', numbers: {}, text: '',
    ...(passed ? {} : { refused: 'CEAP refuses this test: a 5.0% effect is below what 4 weeks can see (6.2%). It would need 9 weeks.' }),
  };
}

test('a guidance plan shows its pairs, power check, new data line and a replay that is never proven by test', async () => {
  render(<GuidanceDetail plan={plan(true)} />);
  expect(screen.getByText('Power check passed')).toBeInTheDocument();
  expect(screen.getByText(/A test needs new data/)).toBeInTheDocument();
  const replay = screen.getByLabelText('Replay, not a test');
  expect(replay).toHaveTextContent('Replay, not a test');
  expect(replay).not.toHaveTextContent(/proven by test/i);
  expect(replay).toHaveTextContent('95% interval -1.1 to +1.7');
  await userEvent.click(screen.getByText('1 matched pairs of zones that do not touch'));
  expect(screen.getByRole('table')).toHaveTextContent('161');
});

test('a refused guidance plan says why and how long it would need', () => {
  render(<GuidanceDetail plan={plan(false)} />);
  expect(screen.getByText('Power check refused')).toBeInTheDocument();
  expect(screen.getByText(/It would need 9 weeks/)).toBeInTheDocument();
});

test('a started guidance test says it waits for new data and cannot report without it', () => {
  const test = { state: 'waiting_for_data', start: '2017-01-01', end: '2017-01-28', program: 'kind: guidance', startedAt: '2026-12-18T19:00:00Z',
    read: { label: 'test', strength: '', from: '', to: '', weeks: 0, pairs: 0, effectPct: 0, lowPct: 0, highPct: 0, perPair: [], halfHigh: 0, stopped: false, text: 'This test cannot report: no new data' } };
  render(<StartedTest test={test} />);
  expect(screen.getByLabelText('Started test')).toHaveTextContent('Window 2017-01-01 to 2017-01-28. This test cannot report: no new data');
});

test('a guidance pair names its zones from the lookup', () => {
  expect(zoneWords('161', 'Midtown Center')).toBe('Midtown Center (161)');
  expect(zoneWords('7')).toBe('zone 7');
});
