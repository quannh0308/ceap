import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { isApprover, readGroups } from '../auth/jwt';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeMatches } from './DatasetChecks';

useMockServer();
beforeEach(() => {
  localStorage.clear();
  server.use(...buildDemoHandlers(API, createDemoState()));
});

function token(groups: string[]): string {
  const body = btoa(JSON.stringify({ 'cognito:groups': groups })).replace(/=+$/, '');
  return `h.${body}.s`;
}

async function openChecks(groups = ['approvers']) {
  const view = renderApp('/data/online_retail_full/quality', { token: token(groups) });
  const card = (await screen.findByRole('heading', { name: 'Proposed checks, to review' })).closest('section') as HTMLElement;
  return { ...view, card };
}

test('the checks tab lists proposed, accepted and built-in checks', async () => {
  const { container, card } = await openChecks();
  const rows = within(within(card).getByRole('list', { name: 'Proposed checks' })).getAllByRole('listitem');
  expect(rows[0]).toHaveTextContent('Invoices starting with C are cancellations');
  expect(rows[0]).toHaveTextContent('Matches 19,494 of 1,067,371 rows (1.8%).');
  expect(rows[0]).toHaveTextContent("Quantity is below 0 and invoice starts with 'C'.");
  expect(rows[0]).toHaveTextContent('Normal, not an error');
  expect(rows[1]).toHaveTextContent('Rule to test');
  expect(rows[1]).toHaveTextContent("Stock code has the pattern '^[0-9]{5}[A-Z]?$'.");
  expect(rows[1]).not.toHaveTextContent('Rule every row meets');
  expect(screen.getByRole('list', { name: 'Built-in checks' })).toHaveTextContent('Counts empty values in every column.');
  expect(screen.getByText(/No accepted checks yet/)).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('accepting the cancellation check moves it to accepted and marks the findings as proposed', async () => {
  const { card } = await openChecks();
  const first = within(within(card).getByRole('list', { name: 'Proposed checks' })).getAllByRole('listitem')[0];
  await userEvent.click(within(first).getByRole('button', { name: 'Accept' }));
  expect(await screen.findByText('Check accepted. It runs with the next checks.')).toBeInTheDocument();
  const accepted = await screen.findByRole('list', { name: 'Accepted checks' });
  expect(accepted).toHaveTextContent('Invoices starting with C are cancellations');
  await userEvent.click(screen.getByRole('link', { name: 'Tables and links' }));
  const health = (await screen.findByRole('heading', { name: 'Data health' })).closest('section') as HTMLElement;
  expect(within(health).getAllByRole('listitem').some((li) => li.textContent?.includes('negative quantity'))).toBe(false);
});

test('editing a check validates the rule on the server', async () => {
  const { card } = await openChecks();
  const second = within(within(card).getByRole('list', { name: 'Proposed checks' })).getAllByRole('listitem')[1];
  await userEvent.click(within(second).getByRole('button', { name: 'Edit' }));
  const rule = within(second).getByRole('textbox', { name: 'Rule (one SQL condition)' });
  await userEvent.clear(rule);
  await userEvent.type(rule, 'stock_code IN (SELECT 1)');
  await userEvent.click(within(second).getByRole('button', { name: 'Save and accept' }));
  expect(await within(second).findByText(/check rule is not allowed/)).toBeInTheDocument();
  await userEvent.clear(rule);
  await userEvent.type(rule, 'length(stock_code) >= 5');
  const explain = within(second).getByRole('textbox', { name: 'In plain words' });
  await userEvent.clear(explain);
  await userEvent.type(explain, 'Product codes have five characters or more.');
  await userEvent.selectOptions(within(second).getByRole('combobox', { name: 'Kind' }), 'expected');
  await userEvent.click(within(second).getByRole('button', { name: 'Save and accept' }));
  const accepted = await screen.findByRole('list', { name: 'Accepted checks' });
  expect(accepted).toHaveTextContent('Product codes have five characters or more.');
  expect(accepted).toHaveTextContent('Normal, not an error');
});

test('a person outside the approvers sees the review actions disabled', async () => {
  const { card } = await openChecks([]);
  expect(within(card).getByText('Only approvers can review checks.')).toBeInTheDocument();
  for (const b of within(card).getAllByRole('button', { name: 'Accept' })) expect(b).toBeDisabled();
});

test('mark as expected on an explain-only finding shows a snackbar and turns it expected', async () => {
  renderApp('/data/online_retail_full/details/tables', { token: token(['approvers']) });
  const health = (await screen.findByRole('heading', { name: 'Data health' })).closest('section') as HTMLElement;
  const buttons = within(health).getAllByRole('button', { name: 'This is normal' });
  expect(buttons).toHaveLength(3);
  const marked = buttons[1].closest('li')?.querySelector('.health-sentence')?.textContent ?? '';
  await userEvent.click(buttons[1]);
  expect(await screen.findByText('Marked as normal. It shows as normal from now on.')).toBeInTheDocument();
  await waitFor(() => expect(health).not.toHaveTextContent(marked));
});

test('approver rights come from the token groups', () => {
  expect(readGroups(token(['approvers', 'x']))).toEqual(['approvers', 'x']);
  expect(readGroups('not-a-token')).toEqual([]);
  expect(readGroups(null)).toEqual([]);
  expect(isApprover('demo')).toBe(true);
  expect(isApprover(token([]))).toBe(false);
  expect(describeMatches({ checkId: 'a', kind: 'rule', column: 'c', explain: '', source: 'proposed', status: 'proposed' })).toBe('Not measured yet.');
  expect(describeMatches({ checkId: 'a', kind: 'rule', column: 'c', explain: '', source: 'proposed', status: 'proposed', matches: 3, rows: 1_000_000 })).toBe('Matches 3 of 1,000,000 rows (under 0.1%). The other 999,997 rows (99.9%) would break it.');
  expect(describeMatches({ checkId: 'a', kind: 'rule', column: 'c', explain: '', source: 'proposed', status: 'proposed', matches: 381, rows: 1_000 })).toBe('Matches 381 of 1,000 rows (38.1%). The other 619 rows (61.9%) would break it.');
  expect(describeMatches({ checkId: 'a', kind: 'expected', column: 'c', explain: '', source: 'proposed', status: 'proposed', matches: 381, rows: 1_000 })).toBe('Matches 381 of 1,000 rows (38.1%).');
});
