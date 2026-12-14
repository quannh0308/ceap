import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeChannel, describeReach, type DataNeed } from './DatasetNeeds';

const approver = `h.${btoa(JSON.stringify({ 'cognito:groups': ['approvers'] }))}.s`;

useMockServer();
beforeEach(() => {
  localStorage.clear();
  server.use(...buildDemoHandlers(API, createDemoState()));
});

test('the overview lists what the data is missing, measured first', async () => {
  const { container } = renderApp('/data/online_retail_full/details/tables');
  const card = (await screen.findByRole('heading', { name: 'What your data is missing' })).closest('section') as HTMLElement;
  const rows = within(await within(card).findByRole('list', { name: 'Missing data' })).getAllByRole('listitem');
  expect(rows[0]).toHaveTextContent('customer_id is empty on 243,007 rows (22.8%).');
  expect(rows[0]).toHaveTextContent('Measured');
  expect(rows[1]).toHaveTextContent('No customer email or phone number.');
  expect(rows[1]).toHaveTextContent('unlocks review-request, ask');
  expect(rows[2]).toHaveTextContent('Proposed by the language model');
  await expectNoSeriousIssues(container);
});

test('asking the owner records the request and shows the text', async () => {
  renderApp('/data/online_retail_full/details/tables', { token: approver });
  const card = (await screen.findByRole('heading', { name: 'What your data is missing' })).closest('section') as HTMLElement;
  const row = within(await within(card).findByRole('list', { name: 'Missing data' })).getAllByRole('listitem')[1];
  await userEvent.click(within(row).getByRole('button', { name: 'Ask the owner for this data' }));
  expect(await within(card).findByText('Asked, waiting for the owner')).toBeInTheDocument();
  expect(within(row).getByText('Recorded, send it yourself')).toBeInTheDocument();
  await userEvent.click(within(row).getByRole('button', { name: 'Copy request' }));
  expect(within(row).getByLabelText('Request for No customer email or phone number')).toHaveTextContent('Suggested column: customer_email');
});

test('a proposed need can be accepted', async () => {
  renderApp('/data/online_retail_full/details/tables', { token: approver });
  const card = (await screen.findByRole('heading', { name: 'What your data is missing' })).closest('section') as HTMLElement;
  const row = within(await within(card).findByRole('list', { name: 'Missing data' })).getAllByRole('listitem')[2];
  await userEvent.click(within(row).getByRole('button', { name: 'Accept' }));
  expect(await within(row).findByRole('button', { name: 'Ask the owner for this data' })).toBeInTheDocument();
});

test('describeReach names the unlocks only when there are some', () => {
  const n = { reach: { rows: 1200 }, unlocks: [] } as unknown as DataNeed;
  expect(describeReach(n)).toBe('Reaches 1,200 rows.');
  expect(describeReach({ ...n, unlocks: ['ask'] })).toBe('Reaches 1,200 rows and unlocks ask.');
});

test('a delivered need shows what changed', async () => {
  const state = createDemoState();
  state.needs = { online_retail_full: [{ needId: 'template:contact', source: 'template', what: 'customer email or phone number', why: 'A new dataset version has this data.', unlocks: ['review-request', 'ask'], reach: { rows: 1_067_371 }, effect: { measured: true, rows: 1_067_371, text: '1,067,371 rows are now actionable. Now available: review-request, ask.' }, status: 'delivered', request: { channel: 'copy', status: 'delivered', sentAt: '2026-12-01T00:00:00Z' } }] };
  server.use(...buildDemoHandlers(API, state));
  renderApp('/data/online_retail_full/details/tables');
  const card = (await screen.findByRole('heading', { name: 'What your data is missing' })).closest('section') as HTMLElement;
  const row = within(await within(card).findByRole('list', { name: 'Missing data' })).getAllByRole('listitem')[0];
  expect(row).toHaveTextContent('Delivered: customer email or phone number.');
  expect(row).toHaveTextContent('1,067,371 rows are now actionable.');
  expect(within(row).getByRole('link', { name: 'Set it up' })).toHaveAttribute('href', '/programs/new');
});

test('describeChannel says how the request reached the owner', () => {
  const sentAt = '2026-12-01T00:00:00Z';
  expect(describeChannel({ channel: 'webhook', status: 'open', sentAt })).toBe('Sent by webhook');
  expect(describeChannel({ channel: 'hand_off', status: 'open', sentAt, file: 'handoff/needs/r/x.jsonl' })).toBe('Hand-off file: handoff/needs/r/x.jsonl');
  expect(describeChannel({ channel: 'copy', status: 'open', sentAt })).toBe('Recorded, send it yourself');
});
