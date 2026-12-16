import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { DEMO_GAPS, DEMO_REMEDY } from '../../demo/health';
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

test('a slice analysis on no examples says Not run and why, and keeps the drift impact', async () => {
  server.use(http.get(`${API}/models/:name/gaps`, () => HttpResponse.json({ ...DEMO_GAPS, state: 'not_run', examples: 0, slices: [],
    verdict: 'Not run: no labelled examples on data version 7.', reason: 'A goal model\'s label joins several outcomes, and the monitor does not build goal examples yet.' })));
  renderApp('/models/low-score-risk@olist_orders/gaps');
  expect(await screen.findByText(/does not build goal examples yet/)).toBeInTheDocument();
  expect(screen.queryByRole('table', { name: 'Confirmed slices, most excess first' })).toBeNull();
  expect(screen.getByRole('list', { name: 'Features by drift impact' })).toBeInTheDocument();
});

test('slices with the same examples show as one row, and the page says whose chances it scores', async () => {
  const slice = DEMO_GAPS.slices[0];
  server.use(http.get(`${API}/models/:name/gaps`, () => HttpResponse.json({ ...DEMO_GAPS, held: 7, scored: 'The slices score the chances of the rule (its band rates, saved with version 6).',
    slices: [{ ...slice, feature: 'days_late', label: 'Days late against the promised date', value: 'missing', also: ['days from purchase to delivery = missing'] }] })));
  renderApp('/models/low-score-risk@olist_orders/gaps');
  expect(await screen.findByText('The slices score the chances of the rule (its band rates, saved with version 6).')).toBeInTheDocument();
  const table = screen.getByRole('table', { name: 'Confirmed slices, most excess first' });
  expect(within(table).getByText(/the same examples as days from purchase to delivery = missing/)).toBeInTheDocument();
  expect(screen.getByText(/7 of the top 10 held on half B: the lower bound of their excess stays above 0. The page shows the top 2./)).toBeInTheDocument();
});

test('the ladder hides caps of zero and names a roll back as a roll back', async () => {
  server.use(http.get(`${API}/models/:name/remedy`, () => HttpResponse.json({ ...DEMO_REMEDY,
    history: [{ at: '2026-12-16T07:12:05Z', rung: 3, action: 'rolled_back', text: 'A person rolled back.' }, { at: '2026-12-16T07:10:00Z', rung: -1, action: 'mode', text: 'A person set the mode from propose to auto.' }] })));
  const { container } = renderApp('/models/low-score-risk@olist_orders/remedy');
  await screen.findByRole('heading', { level: 1, name: 'Remedies: low-score-risk' });
  const rungs = container.querySelectorAll('.rung-row');
  expect(rungs[4]).not.toHaveTextContent('cap USD');
  expect(rungs[3]).toHaveTextContent('cap USD 2.00 a month');
  expect(screen.getByText(/roll back: A person rolled back/)).toBeInTheDocument();
  expect(screen.getByText(/mode: A person set the mode from propose to auto/)).toBeInTheDocument();
  expect(screen.getByText(/with the whole 95% interval of the gain above 0/)).toBeInTheDocument();
});

test('an address with no page says so instead of opening Home', async () => {
  renderApp('/pipeline');
  expect(await screen.findByRole('heading', { level: 1, name: 'No page at this address' })).toBeInTheDocument();
});
