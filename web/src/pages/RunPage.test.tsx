import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState, type DemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { buildOnlineStat, describeChange, describeNoFit, listNoFitReasons } from './RunPage';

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
  expect(await screen.findByText(/Not found. CEAP has no such object, or it belongs to a unit outside your reach/)).toBeInTheDocument();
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

test('a grounded fill shows the passages it came from and what the models cost', async () => {
  const seed = state.runs['r-seed-2'];
  const preview = seed.preview!;
  state.runs['r-g'] = {
    ...seed, runId: 'r-g',
    preview: {
      ...preview, cost: { ...preview.cost, usd: 0.0242, modelUsd: 0.0042 },
      sample: [{ gapId: 'g1', subject: '85123A', field: 'description', eligible: true, proposed: 'enrich', value: 'WHITE HANGING HEART', citations: ['retail_catalog/85123A@0: Item 85123A: white hanging heart t-light holder'] }],
    },
    autofill: { minConfidence: 0.9, fills: { description: 40 }, meanConfidence: 0.95, fellThrough: 3, masked: [{ field: 'description', masked: 1000, filled: 900, correct: 880, accuracy: 0.978, coverage: 0.9, smallSample: false, blockedLowAccuracy: false }] },
    enrich: {
      minConfidence: 0.8, costPerCallUsd: 0.0002, capUsd: 2, calls: 21, fills: 19, overBudget: 0, noFill: { ungrounded: 2 }, tokensIn: 18000, tokensOut: 600,
      spentUsd: 0.0042, estimatedUsd: 0, masked: [{ field: 'description', masked: 20, filled: 19, correct: 18, accuracy: 0.947, coverage: 0.95, smallSample: true, blockedLowAccuracy: false }],
    },
  };
  const { container } = renderApp('/runs/r-g');
  const examples = await screen.findByRole('region', { name: 'Example records' });
  expect(within(examples).getByText('Fill in \u201cWHITE HANGING HEART\u201d from your reference text')).toBeInTheDocument();
  expect(within(examples).getByText('retail_catalog/85123A@0: Item 85123A: white hanging heart t-light holder')).toBeInTheDocument();
  const grounded = screen.getByRole('region', { name: 'Filled from reference text' });
  expect(within(grounded).getByText(/18 of the 19 hidden values it filled were right \(94\.7%\)/)).toBeInTheDocument();
  expect(within(grounded).getByText(/Exact match from other rows: 97\.8% right/)).toBeInTheDocument();
  expect(within(grounded).getByText(/21 model calls cost \$0\.0042/)).toBeInTheDocument();
  expect(within(grounded).getByText(/2 Not grounded in a passage/)).toBeInTheDocument();
  expect(screen.getByText(/Includes \$0\.0042 for the language models/)).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('a practice run with grounded enrich says what a real run would cost', async () => {
  const seed = state.runs['r-seed-1'];
  state.runs['r-gd'] = {
    ...seed, runId: 'r-gd',
    enrich: { minConfidence: 0.8, costPerCallUsd: 0.0002, capUsd: 2, calls: 20, fills: 0, overBudget: 0, noFill: {}, tokensIn: 0, tokensOut: 0, spentUsd: 0.004, estimatedUsd: 0.0114, masked: [] },
  };
  renderApp('/runs/r-gd');
  const grounded = await screen.findByRole('region', { name: 'Filled from reference text' });
  expect(within(grounded).getByText(/A real run would cost about \$0\.0114 for 57 calls, under the daily cap of \$2\.00/)).toBeInTheDocument();
  expect(within(grounded).getByText(/No hidden value was checked yet/)).toBeInTheDocument();
  expect(describeChange({ gapId: 'a', subject: 's', field: 'f', eligible: true, proposed: 'enrich' })).toBe('Fill it from your reference text when a passage says');
});

test('a program scored online shows the monthly cost of online scoring', () => {
  expect(buildOnlineStat()).toEqual([]);
  const [stat] = buildOnlineStat({ scoresPerMonth: 1000000, usdPerMonth: 1.08 });
  expect(stat.label).toBe('Online scoring');
  expect(stat.value).toBe('$1.08');
  expect(stat.caption).toMatch(/1,000,000 records a month/);
  expect(buildOnlineStat({ scoresPerMonth: 2000, usdPerMonth: 0 })[0].value).toBe('Under $0.01');
});

test('a run where no action fits names each reason and its fix', async () => {
  renderApp('/runs/r-seed-2');
  const card = (await screen.findByRole('heading', { name: 'Why no action fits' })).closest('section') as HTMLElement;
  expect(within(card).getByText('28 records got no action.')).toBeInTheDocument();
  const reasons = within(card).getByRole('list', { name: 'Reasons' });
  expect(within(reasons).getAllByRole('listitem').map((li) => li.querySelector('strong')?.textContent)).toEqual(['Costs more than it is worth: 33', 'The channel is not connected: 12']);
  expect(within(reasons).getByRole('link', { name: 'Connect a channel' })).toHaveAttribute('href', '/programs/catalog-fill?tab=setup');
});

test('the example rows name the reason when one reason covers every record with no action', () => {
  const preview = { proposed: { none: 646, ask: 0 }, notes: { channel_not_connected: 646 } } as unknown as Parameters<typeof describeNoFit>[0];
  expect(describeNoFit(preview)).toBe('No action fits: the channel is not connected');
  expect(describeNoFit({ ...preview, notes: { channel_not_connected: 10, not_worth_cost: 5 } })).toBe('No action fits');
  expect(listNoFitReasons({ ...preview, proposed: { ask: 3 } })).toEqual([]);
});
