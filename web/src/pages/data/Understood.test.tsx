import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { buildDemoUnderstood } from '../../demo/flows';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeJoins } from './Understood';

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
