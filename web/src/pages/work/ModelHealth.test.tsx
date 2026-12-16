import { screen, within } from '@testing-library/react';
import { buildDemoHandlers } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { scaleOf } from './healthQueries';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

test('the model health page leads with the verdict, then five loop 2 cards and the panels in order', async () => {
  const { container } = renderApp('/models/low-score-risk@olist_orders/health');
  expect(await screen.findByRole('heading', { level: 1, name: 'Model health: low-score-risk' })).toBeInTheDocument();
  expect(container.querySelector('.health-verdict')).toHaveTextContent(/^Watch Watch on data version 7 \(planted/);
  const steps = screen.getByRole('region', { name: 'Model health steps' });
  const cards = within(steps).getAllByRole('listitem');
  expect(cards).toHaveLength(5);
  expect(cards[0].className).toContain('step-attention');
  expect(within(cards[0]).getByText('Found something')).toBeInTheDocument();
  expect(within(cards[3]).getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/models/low-score-risk@olist_orders/remedy');
  const titles = [...container.querySelectorAll('.card h2, .card h3')].map((h) => h.textContent);
  expect(titles).toEqual(['Data drift per feature', 'Prediction drift', 'Training-serving skew (known at training)', 'Labels', 'Champion vs challenger', 'Health over data versions']);
  expect(screen.getByText(/Data version 7: planted/)).toHaveTextContent('and the shift is planted');
  await expectNoSeriousIssues(container);
});

test('drift bars come sorted with the 0.1 and 0.2 lines and the noise tick, and every number opens its source', async () => {
  const { container } = renderApp('/models/low-score-risk@olist_orders/health');
  const list = await screen.findByRole('list', { name: 'Features, most drifted first' });
  const rows = within(list).getAllByRole('listitem');
  expect(rows[0]).toHaveTextContent('Days from purchase to delivery');
  expect(within(rows[0]).getByText('Drifted')).toBeInTheDocument();
  expect(rows[0].querySelectorAll('.drift-line')).toHaveLength(2);
  expect(rows[0].querySelector('.drift-tick')).not.toBeNull();
  expect(within(rows[0]).getByRole('button', { name: 'PSI of Days from purchase to delivery 0.264: show the source' })).toBeInTheDocument();
  expect(container.querySelector('.ci-cell')).not.toBeNull();
  expect(screen.getByText(/compares them only with each other/)).toBeInTheDocument();
});

test('a model with no monitor run says it is not monitored yet', async () => {
  renderApp('/models/review-writer@olist_orders/health');
  expect(await screen.findByText('Not monitored yet: the first check runs on the next data version.', { selector: 'p:not(.verdict)' })).toBeInTheDocument();
});

test('the portfolio health column links to the model health page', async () => {
  renderApp('/models');
  const link = await screen.findByRole('link', { name: 'Watch: open the model health of low-score-risk' });
  expect(link).toHaveAttribute('href', '/models/low-score-risk@olist_orders/health');
});

test('the drift scale always shows the 0.2 line', () => {
  expect(scaleOf([])).toBe(0.3);
  expect(scaleOf([{ psi: 0.9, nullPsi: 0.01 } as never])).toBe(0.9);
});
