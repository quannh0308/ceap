import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { fillPlaceholders, splitPlaceholders } from './docQueries';
import { moveBlock } from './ReportPage';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

const id = 'a'.repeat(64);

test('placeholders become the pinned numbers; an unknown pin shows a question mark', () => {
  const numbers = [{ pin: id, label: 'orders', value: 52, unit: 'count', text: '52' }];
  expect(fillPlaceholders(`reaches {pin:${id}} orders and {pin:${'b'.repeat(64)}}`, numbers)).toBe('reaches 52 orders and ?');
  expect(splitPlaceholders(`{pin:${id}}`, numbers)[0].number?.text).toBe('52');
});

test('blocks move up and down and stay inside the list', () => {
  const blocks = [{ kind: 'heading' as const }, { kind: 'text' as const }, { kind: 'memo' as const }];
  expect(moveBlock(blocks, 2, -1).map((b) => b.kind)).toEqual(['heading', 'memo', 'text']);
  expect(moveBlock(blocks, 0, -1)).toBe(blocks);
});

test('a proposal makes a memo with six parts, every number a pin, and the interval worded honestly', async () => {
  const { container } = renderApp('/data/olist_orders/proposals');
  await userEvent.click((await screen.findAllByRole('button', { name: 'Make a memo' }))[0]);
  expect(await screen.findByRole('heading', { level: 1, name: 'Decision memo' })).toBeInTheDocument();
  for (const part of ['Problem', 'Evidence', 'Proposal', 'Expected outcome', 'Risks', 'Ask']) expect(screen.getByRole('region', { name: part })).toBeInTheDocument();
  const outcome = screen.getByRole('region', { name: 'Expected outcome' });
  expect(outcome).toHaveTextContent(/^Expected outcomeThis count is likely too high/);
  expect(outcome).toHaveTextContent('If the rate holds: about 31 bad reviews in the 52 orders open as of 2018-10-17, range about 24 to 38.');
  expect(outcome).toHaveTextContent('Cautious case, with the rate of the band "delivered in 21 to 70 days" (15.8%): about 8.2, range about 4 to 14.');
  expect(within(outcome).getByRole('button', { name: 'Pin to report' })).toBeInTheDocument();
  expect(screen.getByText(/Open orders: placed in the 60 days before 2018-10-17/)).toBeInTheDocument();
  expect(outcome).toHaveTextContent('not the effect of the action');
  expect(within(outcome).getByRole('button', { name: /24 low end: show the source/ })).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Share' }));
  expect(await screen.findByText('Waiting for a decision')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Share' })).toBeInTheDocument();
  await expectNoSeriousIssues(container);
  await userEvent.click(screen.getByRole('button', { name: 'Approve' }));
  expect(await screen.findByText(/Decided: Decided on the memo: approve, .* by demo@example.com, on this version \(1\)\./)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument();
});

test('the audit trail lists each decision with what happened after', async () => {
  renderApp('/data/olist_orders/proposals');
  await userEvent.click((await screen.findAllByRole('button', { name: 'Make a memo' }))[0]);
  await userEvent.click(await screen.findByRole('button', { name: 'Share' }));
  await screen.findByText('Waiting for a decision');
  renderApp('/audit');
  expect(await screen.findByRole('heading', { level: 1, name: 'Audit trail' })).toBeInTheDocument();
  expect(await screen.findByText(/share the memo/)).toBeInTheDocument();
  expect(screen.getByText('Nothing yet. CEAP shows it here once it exists.')).toBeInTheDocument();
});

test('a report starts empty, takes a typed number marked as typed, and reorders blocks', async () => {
  renderApp('/reports');
  await userEvent.click(await screen.findByRole('button', { name: 'New report' }));
  expect(await screen.findByRole('textbox', { name: 'Report title' })).toHaveValue('New report');
  await userEvent.click(screen.getByRole('button', { name: 'Add heading' }));
  await userEvent.type(screen.getByRole('textbox', { name: 'Typed number value' }), '2');
  await userEvent.click(screen.getByRole('button', { name: 'Add typed number' }));
  expect(screen.getByText('typed, not pinned')).toBeInTheDocument();
  expect(screen.getByText('Typed, not pinned: a person typed this number, and it has no source.')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Move block 2 up' }));
  await userEvent.click(screen.getByRole('button', { name: 'Save' }));
  expect(await screen.findByText(/Version 2, 2 blocks/)).toBeInTheDocument();
});

test('a report can be deleted after a confirm, and Slides: later is gone', async () => {
  renderApp('/reports');
  await userEvent.click(await screen.findByRole('button', { name: 'New report' }));
  await screen.findByRole('textbox', { name: 'Report title' });
  expect(screen.queryByText('Slides: later')).not.toBeInTheDocument();
  vi.spyOn(window, 'confirm').mockReturnValue(true);
  await userEvent.click(screen.getByRole('button', { name: 'Delete' }));
  expect(await screen.findByRole('heading', { level: 1, name: 'Reports' })).toBeInTheDocument();
  expect(await screen.findByText(/No report yet/)).toBeInTheDocument();
});
