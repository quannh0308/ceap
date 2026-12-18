import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeCost } from './AskedQuestions';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('Actions lists the questions CEAP asked with rank, method, readiness, cost, strength and SQL', async () => {
  renderApp('/data/olist_orders/actions');
  const list = await screen.findByRole('list', { name: 'Questions CEAP asked' });
  const card = within(list).getAllByRole('listitem')[0];
  expect(card).toHaveTextContent('Which payment type moves the most payment value?');
  expect(card).toHaveTextContent('Aggregate');
  expect(card).toHaveTextContent('Ready');
  expect(card).toHaveTextContent('Observed');
  expect(card).toHaveTextContent('Cost under 0.0001 USD');
  expect(within(card).getByText('SQL')).toBeInTheDocument();
  expect(within(card).getByText(/Why rank 1/)).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'What this data cannot answer' })).toHaveTextContent('Personal and key columns');
});

test('picking a role asks again for that role', async () => {
  renderApp('/data/olist_orders/actions');
  await userEvent.click(await screen.findByRole('button', { name: 'Finance' }));
  expect(await screen.findByText(/You picked this role/)).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Finance' })).toHaveAttribute('aria-pressed', 'true');
});

test('a cost reads in USD to four places', () => {
  expect(describeCost(0.00004)).toBe('under 0.0001 USD');
  expect(describeCost(0.0123)).toBe('0.0123 USD');
});
