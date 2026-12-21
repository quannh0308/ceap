import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { buildDemoUnderstood } from '../../demo/flows';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeJoins, toLanes } from './Understood';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

test('the picture carries no state chip, and with the app off it is plain ordered lists', async () => {
  server.use(http.get(`${API}/apps`, () => HttpResponse.json({ items: [{ id: 'drawings', disabled: true, version: '1.0.0', summary: '', runtime: 'declarative', provides: {}, permissions: [], installed: false }] })));
  const { container } = renderApp('/data/olist_orders');
  const panel = await screen.findByRole('region', { name: 'What CEAP understood' });
  await within(panel).findByRole('region', { name: 'Your data' });
  await vi.waitFor(() => expect(panel.querySelector('.cd-plain')).not.toBeNull());
  expect(panel.querySelector('.cd-chip')).toBeNull();
  expect(container.querySelector('.cd-legend')).toBeNull();
});

test('the joins between tables read in words', () => {
  const data = buildDemoUnderstood('shop', 10);
  data.lanes[0].cards.push({ id: 't:lines', icon: 'document', title: 'Order lines 2017', line: '5 order lines', dashed: false });
  data.arrows.push({ from: 't:lines', to: 't:shop', label: 'by order' });
  expect(describeJoins(data)).toEqual(['Order lines 2017 → Orders 2016-2018, by order']);
});

test('a finder card never shows its raw run id, in the customer view or the engineer view', () => {
  const runId = '6e5b5e02-d1a3-5873-dbe3-baee3ff96b4d_45f9a953-1542-98d1-516d-73ecfc88c241';
  const lanes = [{ name: 'What the models found', cards: [{ id: 'f:forecast', icon: 'chart', title: 'Forecast', line: 'No forecast: the columns fit no trip shape', dashed: true, engineer: { icon: 'glue', names: [`find-forecast ${runId}`] } }] }];
  const customer = toLanes('telco', lanes as never, false)[0].cards[0].line;
  const engineer = toLanes('telco', lanes as never, true)[0].cards[0].line;
  expect(customer).toBe('No forecast: the columns fit no trip shape');
  expect(engineer).toBe('No forecast: the columns fit no trip shape · find-forecast');
  expect(`${customer}${engineer}`).not.toContain('6e5b5e02');
});
