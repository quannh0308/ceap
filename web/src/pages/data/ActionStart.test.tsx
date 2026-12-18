import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeOutput } from './ActionStart';
import type { SuggestedAction } from './homeQueries';

useMockServer();

const winBack: SuggestedAction = {
  id: 'segment-at_risk', kind: 'program', by: 'customers', title: 'Weekly win-back list for at risk customers', why: '22,868 customers have not ordered for a while.',
  count: 22868, unit: 'people', rank: 1, state: 'suggested', cadence: 'weekly', link: '/programs/new?template=customer-value&dataset=olist_orders',
};

beforeEach(() => {
  server.use(...buildDemoHandlers(API, createDemoState()));
  server.use(http.get(`${API}/datasets/:id/actions`, () => HttpResponse.json({ id: 'olist_orders', actions: [winBack] })));
});

test('a win-back list says it makes a list and sends nothing, and opens its program set-up', async () => {
  renderApp('/data/olist_orders/actions');
  const card = within(await screen.findByRole('group', { name: 'Suggested actions' })).getAllByRole('listitem')[0];
  expect(card).toHaveTextContent('Makes a weekly list of these people for your campaign tool. CEAP sends nothing; your tool contacts them.');
  expect(within(card).getByRole('link', { name: 'Set up' })).toHaveAttribute('href', '/programs/new?template=customer-value&dataset=olist_orders');
  expect(within(card).queryByRole('button', { name: 'Set up' })).not.toBeInTheDocument();
});

test('only lists and campaigns say what they produce', () => {
  expect(describeOutput({ ...winBack, kind: 'campaign' })).toMatch(/control group/);
  expect(describeOutput({ ...winBack, kind: 'data_request' })).toBeUndefined();
  expect(describeOutput({ ...winBack, by: 'source' })).toBeUndefined();
});

test('a label outcome opens what CEAP learned and starts nothing', async () => {
  const learn: SuggestedAction = {
    id: 'learn-card_history-is_fraud', kind: 'outcome', by: 'ceap', title: 'Learn which card payments are fraud',
    why: 'is_fraud marks 105,740 of 24,937,300 card payments (0.42%). Nothing learns until a person accepts it.', count: 105740, unit: 'card payments',
    rank: 1, state: 'suggested', link: '/data/olist_orders/brain',
  };
  server.use(http.get(`${API}/datasets/:id/actions`, () => HttpResponse.json({ id: 'olist_orders', actions: [learn] })));
  renderApp('/data/olist_orders/actions');
  const card = within(await screen.findByRole('group', { name: 'Suggested actions' })).getAllByRole('listitem')[0];
  expect(within(card).getByRole('link', { name: 'See the outcome' })).toHaveAttribute('href', '/data/olist_orders/brain');
  expect(within(card).queryByRole('button', { name: /start|set up/i })).not.toBeInTheDocument();
});
