import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState, type DemoState } from '../demo/handlers';
import { buildDemoReadout } from '../demo/readouts';
import { seedDemoRuns } from '../demo/runs';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { DriftCard, describeDrift } from './CandidatesCard';
import { describeSaved, initialValues } from './ConnectActions';
import { describeAppChoice } from './ProgramApps';
import { computeWindow } from './ProgramOverview';
import type { Run, RunSummary } from '../api/queries';
import { actedOn, describeReceipts, handOffFile, readHandOffFormat, readReceiptDays } from './ProgramRuns';
import { applyLimits } from './ProgramSetup';

useMockServer();

let state: DemoState;
beforeEach(() => {
  state = seedDemoRuns(createDemoState());
  server.use(...buildDemoHandlers(API, state));
});

test('the overview leads with the result sentence, the bars and the latest run funnel', async () => {
  const { container } = renderApp('/programs/catalog-fill');
  expect(await screen.findByRole('heading', { name: 'Every stock code should have a correct description' })).toBeInTheDocument();
  expect(screen.getByText('Catalog fill, uses Online retail')).toBeInTheDocument();
  expect(screen.getAllByRole('tab').map((t) => t.textContent)).toEqual(['Overview', 'Runs', 'Setup', 'Candidates']);
  expect(await screen.findByText(/got a correct description 15 points more often than the control group \(6 to 24 points\)/)).toBeInTheDocument();
  expect(screen.getByText('46%')).toBeInTheDocument();
  const latest = await screen.findByRole('region', { name: 'Latest real run' });
  expect(within(latest).getByText(/290 CEAP acts, 28 No action fits, 33 Control group, 351 in all/)).toBeInTheDocument();
  expect(within(latest).getByText(/270 Done, 20 Over today/)).toBeInTheDocument();
  await userEvent.selectOptions(screen.getByLabelText('Window'), '7');
  expect(screen.getByLabelText('Window')).toHaveValue('7');
  await expectNoSeriousIssues(container);
});

test('too few outcomes explain the wait instead of 0%', async () => {
  server.use(http.get(`${API}/programs/:id/readout`, () => HttpResponse.json({ ...buildDemoReadout('catalog-fill'), status: 'insufficient_data', uplift: null, arms: { treated: { outcomes: 0, successes: 0, rate: 0 }, holdout: { outcomes: 0, successes: 0, rate: 0 } } })));
  renderApp('/programs/catalog-fill');
  expect(await screen.findByText(/Outcomes arrive after each run/)).toBeInTheDocument();
  expect(screen.queryByText('0%')).not.toBeInTheDocument();
});

test('a program with no real run says when results come', async () => {
  renderApp('/programs/data-fix');
  expect(await screen.findByText(/No real run yet/)).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Try a practice run' })).toHaveAttribute('href', '/programs/data-fix?tab=runs');
});

test('the runs tab lists runs and asks before a real run', async () => {
  renderApp('/programs/review-request?tab=runs');
  expect(await screen.findByRole('tab', { name: 'Candidates' })).toBeInTheDocument();
  const table = await screen.findByRole('region', { name: 'Runs table' });
  expect(await within(table).findByText('351 could act, 290 acted on')).toBeInTheDocument();
  expect(within(table).getByRole('link', { name: 'Real run' })).toHaveAttribute('href', '/runs/r-seed-3');
  await userEvent.click(screen.getByRole('button', { name: 'Start a real run' }));
  const dialog = screen.getByRole('dialog', { name: 'Start a real run?' });
  expect(dialog).toHaveTextContent('waits for an approver');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Start a real run' }));
  await userEvent.click(screen.getByRole('button', { name: 'Start the real run' }));
  expect(await screen.findByText('Real run started.')).toBeInTheDocument();
});

test('a practice run starts from the runs tab', async () => {
  renderApp('/programs/catalog-fill?tab=runs');
  await userEvent.click(await screen.findByRole('button', { name: 'Practice run' }));
  expect(await screen.findByText(/Practice run started/)).toBeInTheDocument();
  expect(state.runs['r-demo-001'].mode).toBe('dry_run');
});

test('the setup tab shows saved state first and edits one section', async () => {
  state.actions['catalog-fill'] = { ask: { channels: { webhook: { enabled: true, reason: '', secretSet: true, url: 'https://hooks.example.com/ask' } }, approvers: [], updatedAt: '2026-12-10T09:00:00Z' } };
  renderApp('/programs/actions'.replace('actions', 'catalog-fill/actions'));
  const ask = await screen.findByRole('region', { name: 'Ask connection' });
  expect(within(ask).getByText(/https:\/\/hooks.example.com\/ask, secret set/)).toBeInTheDocument();
  expect(within(ask).getByText('On')).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'Auto-fill connection' })).toHaveTextContent('Needs no connection');
  await userEvent.click(within(ask).getByRole('button', { name: 'Edit Ask' }));
  expect(within(ask).getByLabelText('Webhook address')).toHaveValue('https://hooks.example.com/ask');
  await userEvent.type(within(ask).getByLabelText('Email sender address'), 'asks@example.com');
  await userEvent.click(within(ask).getByRole('button', { name: 'Save' }));
  expect(await within(ask).findByText(/asks@example.com/)).toBeInTheDocument();
  expect(screen.getByText('Discontinued')).toBeInTheDocument();
  expect(screen.getByText('No app is on for this program.')).toBeInTheDocument();
});

test('budgets and the control group save a new version', async () => {
  renderApp('/programs/catalog-fill?tab=setup');
  const limits = await screen.findByRole('region', { name: 'Budgets and control group' });
  expect(within(limits).getByText(/10% of records left alone/)).toBeInTheDocument();
  await userEvent.click(within(limits).getByRole('button', { name: 'Edit limits' }));
  const field = within(limits).getByLabelText(/Control group, percent/);
  await userEvent.clear(field);
  await userEvent.type(field, '20');
  await userEvent.click(within(limits).getByRole('button', { name: 'Save' }));
  expect(await screen.findByText('Saved as version 2.')).toBeInTheDocument();
  expect(state.programs['catalog-fill'].specYaml).toMatch(/holdout: 0.2/);
});

test('the schedule card says when the next run is and saves a weekly schedule', async () => {
  renderApp('/programs/catalog-fill?tab=setup');
  const card = await screen.findByRole('region', { name: 'Schedule' });
  expect(within(card).getByText('Runs only when someone starts it.')).toBeInTheDocument();
  await userEvent.click(within(card).getByRole('button', { name: 'Change schedule' }));
  await userEvent.selectOptions(within(card).getByLabelText('How often'), 'weekly');
  await userEvent.selectOptions(within(card).getByLabelText('Day'), 'WED');
  await userEvent.click(within(card).getByRole('button', { name: 'Save' }));
  expect(await screen.findByText('Saved as version 2.')).toBeInTheDocument();
  expect(state.programs['catalog-fill'].specYaml).toMatch(/schedule: weekly\(WED\) 06:00/);
  expect(await within(card).findByText(/^Runs every Wednesday at 06:00 UTC\. Next run: Wednesday /)).toBeInTheDocument();
});

test('apps can be turned on and off for one program', async () => {
  renderApp('/programs/catalog-fill?tab=setup');
  const card = await screen.findByRole('region', { name: 'Apps for this program' });
  await userEvent.selectOptions(await within(card).findByLabelText('Installed app'), 'catalog-fill');
  await userEvent.click(within(card).getByRole('button', { name: 'Turn on' }));
  await userEvent.click(await within(card).findByRole('button', { name: 'Turn off Catalog fill' }));
  expect(await within(card).findByText('No app is on for this program.')).toBeInTheDocument();
});

test('program list shows goals first', async () => {
  renderApp('/programs');
  expect(await screen.findByRole('link', { name: /^Every order should get an answer/ })).toHaveAttribute('href', '/programs/review-request');
  expect(screen.getByRole('link', { name: 'New program' })).toHaveAttribute('href', '/programs/new');
  expect(screen.getAllByText('Not run yet').length).toBeGreaterThan(0);
  expect(screen.getAllByRole('link', { name: 'Start a practice run' })[0]).toHaveAttribute('href', expect.stringMatching(/^\/programs\/[a-z-]+\?tab=runs$/));
});

test('helpers', () => {
  expect(computeWindow('7', [], '2026-12-11')).toEqual({ from: '2026-12-04', to: '2026-12-11' });
  expect(computeWindow('real', [], '2026-12-11')).toBeNull();
  expect(actedOn(undefined)).toBe(0);
  expect(describeAppChoice([], [])).toBe('No app is installed yet.');
  expect(describeAppChoice(['a'], ['a'])).toMatch(/Every installed app/);
  expect(describeAppChoice(['a', 'b'], ['a'])).toBeNull();
  expect(describeSaved('fix', { fix: { job: 'ceap-dev-taxi-load', enabled: false, reason: 'job_not_allowed' } })[0]).toEqual({ name: 'Rerun job', on: false, detail: 'ceap-dev-taxi-load' });
  expect(describeSaved('hold', {})).toEqual([]);
  expect(describeSaved('route', { route: { mode: 'webhook', url: 'https://x', enabled: true, reason: null, secretSet: false } })[0].detail).toBe('https://x');
  expect(describeSaved('enrich', {})).toEqual([]);
  expect(initialValues('route', {})).toEqual({ url: '' });
  expect(initialValues('enrich', {})).toEqual({});
  expect(applyLimits({ program: 'p', dataset: 'd' }, '', { asks_per_owner_per_day: '5' }).arbitration).toEqual({ budget: { asks_per_owner_per_day: 5 } });
});

test('the candidates tab shows each scorecard in plain words', async () => {
  renderApp('/programs/catalog-fill?tab=candidates');
  expect(await screen.findByText('auto_fill:lookup_same_key')).toBeInTheDocument();
  expect(screen.getByText(/Champion: in use today\. 85% right on 100 test rows \(95% range 78% to 92%\), no model cost\./)).toBeInTheDocument();
  expect(screen.getByText(/Did not beat the champion on the test set\. 0% right on 20 test rows/)).toBeInTheDocument();
});

test('the candidates tab shows drift per model input', async () => {
  renderApp('/programs/review-request?tab=candidates');
  expect(await screen.findByText('Checked on 2026-12-14. 1 of 3 inputs drifted, so the model may score worse than it did in training.')).toBeInTheDocument();
  expect(screen.getByText('freight value')).toBeInTheDocument();
  expect(screen.getByText('0.310')).toBeInTheDocument();
  expect(screen.getByText('Drifted')).toBeInTheDocument();
});

test('drift says when no check has run yet', () => {
  render(<DriftCard />);
  expect(screen.getByText(/No drift check yet/)).toBeInTheDocument();
  expect(describeDrift({ week: '2026-12-07', limit: 0.2, features: [{ feature: 'price', psi: 0.01, drifted: false }] })).toBe('Checked on 2026-12-07. No input has drifted.');
});

test('a hand-off program names the file each real run wrote', () => {
  expect(readHandOffFormat({ actions: [{ kind: 'hand_off', format: 'csv' }] })).toBe('csv');
  expect(readHandOffFormat({ actions: [{ kind: 'hand_off' }] })).toBe('jsonl');
  expect(readHandOffFormat({ actions: [{ kind: 'ask' }] })).toBeUndefined();
  const summary = { runId: 'r1', mode: 'live', status: 'succeeded', startedAt: '2026-12-13T00:00:00Z' } as RunSummary;
  const detail = { counts: { executed: 49 } } as unknown as Run;
  expect(handOffFile('win-back', summary, 'jsonl', detail)).toBe('49 in handoff/win-back/r1.jsonl');
  expect(handOffFile('win-back', { ...summary, mode: 'dry_run' }, 'jsonl', detail)).toBe('');
});

test('the runs tab counts receipts per run; a missing receipt is pending, then unknown, never sent', () => {
  expect(readReceiptDays({})).toBe(3);
  expect(readReceiptDays({ receipts: { window_days: 5 } })).toBe(5);
  const run = { mode: 'live', startedAt: '2026-12-13T00:00:00Z', finishedAt: '2026-12-13T00:10:00Z', counts: { executed: 51, receipts: { sent: 38, skipped: 5, failed: 1 } } } as unknown as Run;
  const inside = Date.parse('2026-12-14T00:00:00Z');
  const after = Date.parse('2026-12-17T00:00:00Z');
  expect(describeReceipts(run, 3, inside)).toBe('38 sent, 5 skipped, 1 failed, 7 pending');
  expect(describeReceipts(run, 3, after)).toBe('38 sent, 5 skipped, 1 failed, 7 unknown');
  expect(describeReceipts({ ...run, counts: { executed: 2 } } as unknown as Run, 3, inside)).toBe('0 sent, 0 skipped, 0 failed, 2 pending');
  expect(describeReceipts({ ...run, mode: 'dry_run' } as unknown as Run, 3, inside)).toBe('');
});
