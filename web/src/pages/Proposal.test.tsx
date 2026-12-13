import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoProposal, createAgentState } from '../demo/agent';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { formatRate } from './OpsAgentCard';
import { findProposal } from './Proposal';

useMockServer();

function seedState() {
  const state = createDemoState();
  state.actions['review-request'] = { ask: { channels: { webhook: { enabled: false, reason: 'timeout', secretSet: false } }, approvers: [], updatedAt: '2026-12-10T09:00:00Z' } };
  state.agent = { ...createAgentState(), enabled: true, proposals: [buildDemoProposal('conn-review-request', 'review-request')] };
  return state;
}

test('home shows the proposal under its attention item, and Accept opens the change', async () => {
  const state = seedState();
  server.use(...buildDemoHandlers(API, state));
  const { container } = renderApp('/');
  const card = await screen.findByRole('group', { name: 'Agent proposal for review-request' });
  expect(card).toHaveTextContent('The webhook test for this program failed');
  expect(card.closest('li')).toHaveTextContent(/Review request: Webhook is turned off/);
  expect(within(card).getByRole('link', { name: '/programs/review-request?tab=setup' })).toBeInTheDocument();
  await expectNoSeriousIssues(container);
  await userEvent.click(within(card).getByRole('button', { name: 'Accept' }));
  expect(await screen.findByText(/Accepted. Make the change/)).toBeInTheDocument();
  expect(state.agent?.proposals[0].status).toBe('accepted');
});

test('dismiss hides the proposal and a paused agent says so', async () => {
  const state = seedState();
  server.use(...buildDemoHandlers(API, state));
  renderApp('/');
  const card = await screen.findByRole('group', { name: 'Agent proposal for review-request' });
  await userEvent.click(within(card).getByRole('button', { name: 'Dismiss' }));
  expect(await screen.findByText('Dismissed.')).toBeInTheDocument();
  expect(state.agent?.proposals[0].status).toBe('dismissed');
  server.use(http.get(`${API}/proposals`, () => HttpResponse.json({ items: [], paused: true })));
  renderApp('/');
  expect(await screen.findByText(/The agent is paused for today/)).toBeInTheDocument();
});

test('settings turns the agent on and shows the accept rate', async () => {
  const state = seedState();
  state.agent = createAgentState();
  server.use(...buildDemoHandlers(API, state));
  renderApp('/settings/operations');
  const card = await screen.findByRole('region', { name: 'Operations agent' });
  expect(card).toHaveTextContent('Off');
  expect(card).toHaveTextContent('No decisions in the last 30 days');
  await userEvent.click(within(card).getByRole('button', { name: 'Turn the agent on' }));
  expect(await within(card).findByRole('button', { name: 'Turn the agent off' })).toBeInTheDocument();
  expect(state.agent.enabled).toBe(true);
});

test('helpers pick open proposals and word the rate', () => {
  const p = buildDemoProposal('run-r1', 'catalog-fill');
  expect(findProposal([p], 'run-r1')).toBe(p);
  expect(findProposal([{ ...p, status: 'dismissed' }], 'run-r1')).toBeUndefined();
  expect(formatRate(0.5, 4)).toBe('50% of 4 proposals accepted in the last 30 days');
  expect(formatRate(undefined, 0)).toBe('No decisions in the last 30 days');
});
