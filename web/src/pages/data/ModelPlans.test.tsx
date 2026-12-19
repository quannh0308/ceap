import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

const base = { questionId: '', evidence: [], saw: [], score: 0, effect: 'Effect unknown, needs a test.', lever: 'move' };
const peak = {
  ...base, id: 'pp-ab3bfbb2b9e5a8e7', goal: 'Fewer riders caught in forecast traffic peaks', rank: 1, kind: 'guidance', title: 'Warn riders before forecast traffic peaks',
  where: '2 zone-hours in 2 zones', who: "you, through your app's push route", next: 'holdout test with matched zone pairs',
  peak: {
    kind: 'peak_push', planId: 'pp-ab3bfbb2b9e5a8e7', state: 'proposed', label: 'replay, not a test', route: 'webhook', leadMinutes: 45, control: ['236', '90'],
    slots: [
      { zone: '162', name: 'Midtown East', at: '2017-01-03T18:00:00Z', sendAt: '2017-01-03T17:15:00Z', rides: 797, low: 662, high: 892, held: '236', heldName: 'Upper East Side North',
        text: 'Heavy traffic expected in Midtown East around 18:00. Trips may be slow. Leave earlier or plan another way.' },
      { zone: '43', name: 'Central Park', at: '2017-01-03T16:00:00Z', sendAt: '2017-01-03T15:15:00Z', rides: 366, low: 300, high: 427, held: '90', heldName: 'Flatiron', text: 'x' },
    ],
    audience: { rides: 1163, low: 962, high: 1319, label: 'rides expected, not people reached' },
    method: 'xgboost', measure: 'Rides per zone-hour against the held-out zone.', waits: 'Wait times: not in this data. Your app can send them back.', stop: 'Stops half way.',
    feePolicy: false, text: '', sql: '',
  },
  accept: { can: true },
};
const warning = {
  ...base, id: 'mw-card_history-8-5192', goal: 'Less card fraud at risky merchants', rank: 2, kind: 'route', title: 'Warn cardholders who paid at sellers with merchant code 5192',
  where: '1,504 cards, half held out', who: "the card issuer's own system", next: 'holdout test',
  warning: { kind: 'merchant_warning', planId: 'mw-card_history-8-5192', state: 'proposed', mcc: '5192', type: 'sellers with merchant code 5192', rows: 31610, fraud: 12559,
    share: 39.73, overall: 0.42, times: 93.7, cards: 1504, holdout: 0.5, message: 'We saw unusual activity at some sellers. Check your recent payments.', measure: '', text: '', sql: '' },
  accept: { can: false, reason: 'the power check did not pass' },
};

beforeEach(() => {
  server.use(...buildDemoHandlers(API, createDemoState()));
  server.use(
    http.get(`${API}/datasets/olist_orders/proposals`, () => HttpResponse.json({ id: 'olist_orders', mode: 'data_only', state: 'ready', proposals: [], business: [peak, warning] })),
    http.post(`${API}/families/olist_orders/actions/:planId/accept`, ({ params }) => HttpResponse.json({
      planId: params.planId, kind: 'peak_push', program: 'peak-push-olist-orders', programVersion: 1, sent: false, routeSet: false,
      text: 'Accepted. It is now program peak-push-olist-orders. Nothing was sent: no route is set for it.',
    })),
  );
});

test('a peak push shows zones by name, rides not people, the held-out zones and an Accept that sends nothing', async () => {
  renderApp('/data/olist_orders/actions');
  const business = await screen.findByRole('list', { name: 'Business actions' });
  const card = within(business).getAllByRole('listitem')[0];
  expect(card).toHaveTextContent('1,163 rides expected, not people reached');
  expect(within(card).getByRole('table')).toHaveTextContent('Midtown East');
  expect(within(card).getByRole('table')).not.toHaveTextContent('162');
  expect(card).toHaveTextContent('No push goes to Upper East Side North, Flatiron');
  expect(card).toHaveTextContent('Replay, not a test');
  await userEvent.click(within(card).getByRole('button', { name: 'Accept' }));
  expect(await within(card).findByText(/Nothing was sent: no route is set/)).toBeInTheDocument();
});

test('a merchant warning shows its cards as a count and an action that cannot be accepted says why', async () => {
  renderApp('/data/olist_orders/actions');
  const business = await screen.findByRole('list', { name: 'Business actions' });
  const card = within(business).getAllByRole('listitem')[1];
  expect(card).toHaveTextContent('1,504 cards used there in the last 30 days of data; 50% are held out');
  expect(card).toHaveTextContent('never says a card is stolen');
  expect(within(card).queryByRole('button', { name: 'Accept' })).toBeNull();
  expect(card).toHaveTextContent('Cannot be accepted: the power check did not pass');
});
