import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();

test('a person corrects what one row of a table is called', async () => {
  const sent: unknown[] = [];
  server.use(...buildDemoHandlers(API, createDemoState()));
  server.use(http.put(`${API}/families/:id/nouns`, async ({ request }) => {
    sent.push(await request.json());
    return HttpResponse.json({ nouns: { olist_orders: 'purchase' } });
  }));
  renderApp('/data/olist_orders/details/tables');
  const card = await screen.findByRole('region', { name: 'What this data is' });
  expect(await within(card).findByText('order')).toBeInTheDocument();
  await userEvent.click(within(card).getByRole('button', { name: 'Edit' }));
  const box = within(card).getByRole('textbox', { name: 'One row is one' });
  await userEvent.clear(box);
  await userEvent.type(box, 'Purchase');
  await userEvent.click(within(card).getByRole('button', { name: 'Save' }));
  expect(await screen.findByText('One row of olist_orders is now called a purchase.')).toBeInTheDocument();
  expect(sent).toEqual([{ dataset: 'olist_orders', noun: 'Purchase' }]);
});
