import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { sparkPath } from './StoryCard';
import { monthWords } from './CleanRules';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('the Summary opens with the data story: numbered statements, their SQL and the shape line', async () => {
  renderApp('/data/olist_orders');
  const story = await screen.findByRole('region', { name: 'Data story' });
  expect(within(story).getAllByRole('list')[0]).toHaveAttribute('title', expect.stringContaining('Transactions: one row per order'));
  const items = within(story).getAllByRole('listitem');
  expect(items[0]).toHaveTextContent('Transactions by month go from 4 in month 2016-09');
  expect(within(items[0]).getByRole('img', { name: /Line over 3 values/ })).toBeInTheDocument();
  expect(within(items[0]).getByText('SQL and cube rows')).toBeInTheDocument();
});

test('a story that is not built says why and builds again once', async () => {
  renderApp('/data/paysim');
  const story = await screen.findByRole('region', { name: 'Data story' });
  expect(story).toHaveTextContent('Story not built: counts do not match: the cube holds 99,440 rows, the version 99,441.');
  await userEvent.click(within(story).getByRole('button', { name: 'Build again' }));
  expect(await within(story).findByText(/Transactions by month/)).toBeInTheDocument();
});

test('Quality shows each clean rule with its count, months and example rows, and the field starts', async () => {
  renderApp('/data/olist_orders/quality');
  const rules = await screen.findByRole('region', { name: 'Clean rules' });
  expect(rules).toHaveTextContent('negative payment value');
  expect(rules).toHaveTextContent('11 rows');
  await userEvent.click(within(rules).getByText('One example row'));
  expect(within(rules).getByRole('table')).toHaveTextContent('-4.00');
  expect(within(rules).getAllByRole('columnheader')[0]).toHaveTextContent('payment_value');
  const starts = await screen.findByRole('region', { name: 'Field starts' });
  expect(starts).toHaveTextContent('Not set while order status is canceled');
});

test('the chart path spans the box and months read as words', () => {
  expect(sparkPath([{ label: 'a', value: 0 }, { label: 'b', value: 10 }])).toBe('M0.0,48.0 L240.0,0.0');
  expect(sparkPath([{ label: 'a', value: 1 }])).toBe('');
  expect(monthWords(['2014-01', '2014-02', '2014-03', '2014-04', '2014-05'])).toBe(' Most in 2014-01, 2014-02, 2014-03, 2014-04 and 1 more months.');
  expect(monthWords([])).toBe('');
});
