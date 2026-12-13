import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState, type DemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeChange } from './RunPage';

useMockServer();

let state: DemoState;
beforeEach(() => {
  state = seedDemoRuns(createDemoState());
  server.use(...buildDemoHandlers(API, state));
});

test('a finished real run is titled with its goal and its funnel adds up', async () => {
  const { container } = renderApp('/runs/r-seed-2');
  expect(await screen.findByRole('heading', { name: /Every stock code should have a correct description: Real run, (yesterday|\d+ days ago)/ })).toBeInTheDocument();
  expect(screen.getByText('Finished')).toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'Approval' })).not.toBeInTheDocument();
  const stats = screen.getByRole('list', { name: 'Key numbers' });
  expect(within(stats).getByText('412')).toBeInTheDocument();
  expect(within(stats).getByText(/61 were left out/)).toBeInTheDocument();
  expect(screen.getByText(/290 CEAP acts, 28 No action fits, 33 Control group, 351 in all/)).toBeInTheDocument();
  expect(screen.getByText(/270 Done, 20 Over today\u2019s budget, 290 in all/)).toBeInTheDocument();
  expect(screen.getByText('Of the 290 CEAP acted on')).toBeInTheDocument();
  expect(screen.getByText('All 351 records CEAP could act on')).toBeInTheDocument();
  const examples = screen.getByRole('region', { name: 'Example records' });
  expect(within(examples).getByText('Left out by a rule')).toBeInTheDocument();
  expect(within(examples).getAllByText('Auto-fill').length).toBeGreaterThan(0);
  expect(within(examples).getByText('Fill in \u201cCHRISTMAS CRAFT WHITE FAIRY\u201d')).toBeInTheDocument();
  expect(within(examples).getByText('Ask \u201cCould you tell us the Description for 84879?\u201d')).toBeInTheDocument();
  expect(within(examples).getByText('--')).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('a run that waited on a channel limit says how many were over the rate limit', async () => {
  const run = state.runs['r-seed-2'];
  if (run.counts) run.counts.overRateLimit = 7;
  renderApp('/runs/r-seed-2');
  expect(await screen.findByText('Over the rate limit: 7 waited for their turn on the channel. None were dropped.')).toBeInTheDocument();
});

test('a practice run says nothing was changed', async () => {
  renderApp('/runs/r-seed-1');
  expect(await screen.findByText(/Nothing was changed/)).toBeInTheDocument();
  expect(screen.getByText('Would act on')).toBeInTheDocument();
});

test('a run waiting for approval shows the approve bar', async () => {
  renderApp('/programs/catalog-fill?tab=runs');
  await userEvent.click(await screen.findByRole('button', { name: 'Start a real run' }));
  await userEvent.click(screen.getByRole('button', { name: 'Start the real run' }));
  const bar = await screen.findByRole('region', { name: 'Approval' });
  await userEvent.click(within(bar).getByRole('button', { name: 'Approve' }));
  expect(await screen.findByText('Run approved. CEAP is acting now.')).toBeInTheDocument();
  expect(await screen.findByText('Finished')).toBeInTheDocument();
});

test('reject and a non-approver', async () => {
  state.runs['r-x'] = { ...state.runs['r-seed-2'], runId: 'r-x', status: 'awaiting_approval' };
  renderApp('/runs/r-x');
  await userEvent.click(await screen.findByRole('button', { name: 'Reject' }));
  expect(await screen.findByText('Run rejected. Nothing was sent.')).toBeInTheDocument();
  state.runs['r-y'] = { ...state.runs['r-seed-2'], runId: 'r-y', status: 'awaiting_approval' };
  server.use(http.post(`${API}/runs/r-y/approve`, () => HttpResponse.json({ code: 'not_an_approver', message: 'not an approver', details: [] }, { status: 403 })));
  renderApp('/runs/r-y');
  await userEvent.click(await screen.findByRole('button', { name: 'Approve' }));
  expect(await screen.findByText(/Only the approvers named on this program/)).toBeInTheDocument();
  expect(screen.getAllByRole('button', { name: 'Approve' }).at(-1)).toBeDisabled();
});

test('a failed or missing run explains itself', async () => {
  state.runs['r-f'] = { ...state.runs['r-seed-2'], runId: 'r-f', status: 'failed', preview: null, error: { code: 'too_many_gaps', message: 'the gap query found too many gaps' } };
  renderApp('/runs/r-f');
  expect(await screen.findByText(/the gap query found too many gaps/)).toBeInTheDocument();
  renderApp('/runs/nope');
  expect(await screen.findByText(/run not found/)).toBeInTheDocument();
});

test('the change column shows -- when the run has no value or question', () => {
  expect(describeChange({ gapId: 'a', subject: 's', field: 'f', eligible: true, proposed: 'auto_fill' })).toBe('--');
  expect(describeChange({ gapId: 'a', subject: 's', field: 'f', eligible: true, proposed: 'hold' })).toBe('--');
});

test('the run page links to the trace when the stage publishes its run machine', async () => {
  renderApp('/runs/r-seed-2', { config: { region: 'us-east-1', runMachineArn: 'arn:aws:states:us-east-1:111122223333:stateMachine:ceap-test-run' } });
  const link = await screen.findByRole('link', { name: 'Open the trace' });
  expect(link.getAttribute('href')).toContain('executions/details/');
  expect(link.getAttribute('target')).toBe('_blank');
});
