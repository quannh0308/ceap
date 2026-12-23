import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { isGoToKey, moveActive } from './GoTo';
import { tallyStates } from './Pipeline';
import { formatPinned, unitOf } from './SourcePanel';
import type { Pin, StepCard } from './queries';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

const sqlPin: Pin = {
  id: 'a'.repeat(64), kind: 'sql', label: 'orders', value: 99441, sql: 'SELECT count(*) FROM "ds_olist_orders"', queryId: 'q-1',
  reads: [{ dataset: 'olist_orders', version: 1, snapshot: '51' }], ranAt: '2026-12-15T20:00:00Z',
};
const derivedPin: Pin = { id: 'b'.repeat(64), kind: 'derived', label: 'tables READY', value: 1, formula: 'count of READY tables', inputs: ['a'.repeat(64)] };

test('the family menu shows Pipeline first, and the page draws loop 1 as eight cards with a run state label each', async () => {
  const { container } = renderApp('/data/olist_orders/pipeline');
  expect(await screen.findByRole('heading', { level: 1, name: 'Pipeline' })).toBeInTheDocument();
  const menu = screen.getByRole('navigation', { name: 'Data sections' });
  expect(within(menu).getAllByRole('link')[0]).toHaveTextContent('Pipeline');
  const loop1 = screen.getByRole('region', { name: 'How CEAP read your data' });
  const cards = within(loop1).getAllByRole('listitem').filter((li) => li.className.startsWith('step-card'));
  expect(cards).toHaveLength(8);
  expect(cards[3].className).toContain('step-attention');
  expect(within(cards[3]).getByText('Needs attention')).toBeInTheDocument();
  expect(within(cards[3]).getByText(/Open Quality to see/)).toBeInTheDocument();
  expect(within(cards[1]).getByRole('link', { name: 'Open Tables and links' })).toHaveAttribute('href', '/data/olist_orders/details/tables');
  expect(cards.every((c) => /^Runs /.test(c.querySelector('.step-runs')?.textContent ?? ''))).toBe(true);
  expect(cards[1]).toHaveTextContent('Runs inside the load, in the flow When new data lands.');
  expect(await screen.findByRole('heading', { level: 2, name: /^Flows CEAP runs \(\d+\)$/ })).toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'Model health' })).toBeNull();
  const order = [...container.querySelectorAll('.flows, .fold')].map((e) => e.className.split(' ')[0]);
  expect(order[0]).toBe('flows');
  await expectNoSeriousIssues(container);
});

test('no card shows a capability state or a milestone, and Pipeline leaves the build roadmap to Settings', async () => {
  renderApp('/data/olist_orders/pipeline');
  const loop1 = await screen.findByRole('region', { name: 'How CEAP read your data' });
  expect(loop1).not.toHaveTextContent(/Partly built|Not built yet|milestone/i);
  expect(screen.queryByText('What CEAP can do')).not.toBeInTheDocument();
});

test('a number opens its Source panel, and a sql pin can run again', async () => {
  server.use(http.get(`${API}/pins/:id`, ({ params }) => HttpResponse.json(String(params.id) === sqlPin.id ? sqlPin : derivedPin)));
  renderApp('/data/olist_orders/pipeline');
  await userEvent.click(await screen.findByRole('button', { name: /rows: show the source/ }));
  const panel = await screen.findByRole('dialog', { name: 'Source of this number' });
  expect(await within(panel).findByText('Worked out from other numbers', { exact: false })).toBeInTheDocument();
  await userEvent.click(await within(panel).findByRole('button', { name: /99,441 orders \(SQL\): show its source/ }));
  expect(await within(panel).findByText('SELECT count(*) FROM "ds_olist_orders"')).toBeInTheDocument();
  expect(within(panel).getByText('51')).toBeInTheDocument();
  await userEvent.click(within(panel).getByRole('button', { name: 'Run again' }));
  expect(await within(panel).findByText(/Now nothing, pinned nothing: the same result/)).toBeInTheDocument();
  await userEvent.click(within(panel).getByRole('button', { name: 'Back' }));
  expect(await within(panel).findByText('count of READY tables')).toBeInTheDocument();
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByRole('dialog', { name: 'Source of this number' })).not.toBeInTheDocument();
});

test('a job pin shows its job, run and the page that holds it', async () => {
  renderApp('/data/olist_orders/pipeline');
  await userEvent.click(await screen.findByRole('button', { name: /quality issue open: show the source/ }));
  const panel = await screen.findByRole('dialog', { name: 'Source of this number' });
  expect(await within(panel).findByText(/one run per table version \(olist_orders@1\)/)).toBeInTheDocument();
  expect(within(panel).getByText('Written by a CEAP job', { exact: false })).toBeInTheDocument();
  expect(within(panel).getByText(/CEAP keeps no query that gives it again/)).toBeInTheDocument();
  expect(within(panel).getByRole('button', { name: 'Pin to report' })).toBeInTheDocument();
});

test('/models opens the models page and /settings/models redirects to it; Reports says what comes', async () => {
  renderApp('/settings/models');
  expect(await screen.findByRole('heading', { level: 1, name: 'Model portfolio' })).toBeInTheDocument();
  expect(await screen.findByText('The rule decides: the model finds 2.8% more than the rule (a relative gain), and the bar is 10%.')).toBeInTheDocument();
  expect(screen.getByText('about 31 bad reviews spotted early in the 52 orders open now, one 60-day window (about 3.6 a week)')).toBeInTheDocument();
  renderApp('/reports');
  expect(await screen.findByText('No memo yet')).toBeInTheDocument();
});

test('Go to opens with / and Ctrl+K and finds a dataset by its name in words', async () => {
  renderApp('/');
  await screen.findByRole('heading', { level: 1 });
  fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
  const box = screen.getByRole('combobox');
  await waitFor(() => expect(box).toHaveFocus());
  await userEvent.type(box, 'olist');
  expect((await screen.findAllByRole('option', { name: /^Data ?Olist Orders/ }))[0]).not.toHaveTextContent('olist_orders');
  await userEvent.keyboard('{Enter}');
  expect(await screen.findByRole('navigation', { name: 'Data sections' })).toBeInTheDocument();
  expect(isGoToKey({ key: '/', ctrlKey: false, metaKey: false, target: document.body })).toBe(true);
  expect(isGoToKey({ key: '/', ctrlKey: false, metaKey: false, target: document.createElement('input') })).toBe(false);
  expect(moveActive('ArrowDown', 0, 3)).toBe(1);
  expect(moveActive('ArrowDown', 2, 3)).toBe(2);
  expect(moveActive('ArrowUp', 0, 3)).toBe(0);
});

test('helpers count states, format pinned values and read a pin unit', () => {
  const card = (state: string) => ({ state }) as StepCard;
  expect(tallyStates([card('done'), card('done'), card('attention'), card('not_run')])).toEqual([{ state: 'done', n: 2 }, { state: 'attention', n: 1 }, { state: 'not_run', n: 1 }]);
  expect(formatPinned(0.9501, 'share')).toBe('95%');
  expect(formatPinned(443707, 'count')).toBe('443,707');
  expect(formatPinned(0.38994, 'score')).toBe('0.390');
  expect(formatPinned(31.105, 'count')).toBe('31');
  expect(formatPinned(3.64, 'count')).toBe('3.6');
  expect(unitOf({ ...sqlPin, value: 0.95 })).toBe('share');
  expect(unitOf({ ...sqlPin, params: { unit: 'count' } })).toBe('count');
  expect(unitOf({ ...sqlPin, value: 31.1 })).toBe('count');
  expect(unitOf({ ...sqlPin, kind: 'job', job: 'monitor', label: 'PSI of Days late', value: 0.39 })).toBe('score');
});
