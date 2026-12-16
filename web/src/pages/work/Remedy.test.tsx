import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

test('where the error comes from leads with the verdict, then the confirmed slices and the features', async () => {
  const { container } = renderApp('/models/low-score-risk@olist_orders/gaps');
  expect(await screen.findByRole('heading', { level: 1, name: 'Where the error comes from: low-score-risk' })).toBeInTheDocument();
  expect(container.querySelector('.verdict')).toHaveTextContent(/^The error comes most from buyer region = RJ/);
  const table = screen.getByRole('table', { name: 'Confirmed slices, most excess first' });
  expect(within(table).getByText('Buyer region = RJ')).toBeInTheDocument();
  expect(screen.getByText(/add up to 1 only within one feature/)).toBeInTheDocument();
  expect(screen.getByRole('list', { name: 'Features by drift impact' })).toHaveTextContent('100.0% of the drift impact');
  await expectNoSeriousIssues(container);
});

test('the remedies page shows the next step, the rungs for this path and the mode switch', async () => {
  const { container } = renderApp('/models/low-score-risk@olist_orders/remedy');
  expect(await screen.findByRole('heading', { level: 1, name: 'Remedies: low-score-risk' })).toBeInTheDocument();
  expect(container.querySelector('.verdict')).toHaveTextContent(/^Next: No repair yet/);
  const rungs = container.querySelectorAll('.rung-row');
  expect(rungs).toHaveLength(6);
  expect(rungs[0].className).toContain('rung-off');
  expect(rungs[3]).toHaveTextContent('about USD 0.06 a run');
  const group = screen.getByRole('group', { name: 'Remedy mode' });
  expect(within(group).getByRole('button', { name: 'Propose' })).toHaveAttribute('aria-pressed', 'true');
  await userEvent.click(within(group).getByRole('button', { name: 'Auto' }));
  expect(await within(group).findByRole('button', { name: 'Auto' })).toHaveAttribute('aria-pressed', 'true');
  expect(screen.queryByRole('button', { name: 'Roll back' })).toBeNull();
  await expectNoSeriousIssues(container);
});
