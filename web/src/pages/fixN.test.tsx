import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeModel } from './data/brainWords';
import type { DataHome, LearnedModel } from './data/homeQueries';
import { pickChore } from './data/Summary';
import { describeReversed, listHealthFindings, type Finding } from './DatasetStory';
import { describeProgram } from './ProgramOverview';
import { findPlanId } from './programTitle';

useMockServer();

const finding = (checkId: string, kind: string, extra: Partial<Finding> = {}): Finding =>
  ({ checkId, kind: 'not_empty', column: checkId, explain: checkId, source: 'built_in', failing: 10, share: 0.1, examples: [], fit: { kind, label: kind, reason: 'r' }, ...extra }) as Finding;

test('the data health list leaves out blanks that are empty by design', () => {
  const list = listHealthFindings([finding('airport_fee', 'expected'), finding('fare_amount', 'fix'), finding('volume', 'explain')]);
  expect(list.map((f) => f.checkId)).toEqual(['fare_amount', 'volume']);
});

test('a finding that carries reversals says how many were left out', () => {
  expect(describeReversed(finding('fare_amount', 'fix', { reversed: 110_923 }))).toBe('110,923 reversals left out');
  expect(describeReversed(finding('tip_amount', 'fix'))).toBeUndefined();
});

test('an issue with no action of its own offers no chore', () => {
  const home = { actions: [{ id: 'status-columns' }, { id: 'request-k_symbol' }] } as unknown as DataHome;
  expect(pickChore(home, { actionId: undefined } as never)).toBeUndefined();
  expect(pickChore(home, { actionId: 'request-k_symbol' } as never)).toEqual({ id: 'request-k_symbol' });
});

test('a model no action reads says so, not that CEAP ranks actions with it', () => {
  const text = 'Not used: no action reads its scores yet, and it is weak (AUC 0.58), so it is for ranking only.';
  expect(describeModel({ state: 'champion', use: { state: 'not_used', text } } as LearnedModel)).toBe(text);
});

test('a guidance program says what CEAP sends, and a route names your webhook', () => {
  expect(describeProgram({ subject: 'pu_location_id', actions: [{ kind: 'guidance', mode: 'webhook' }] }, 'nyc_yellow')[2]).toBe('For each gap it finds, CEAP will send a timed guidance message to your webhook.');
  expect(describeProgram({ subject: 'card', actions: [{ kind: 'route', mode: 'webhook' }] }, 'card_history')[2]).toBe('For each gap it finds, CEAP will send it to your webhook.');
});

const PEAK = `program: peak-push
dataset: online_retail
subject: stock_code
success: outcome_query
actions:
  - kind: guidance
    mode: webhook
    arguments:
      plan_id: pp-1
`;

test('a program with no title of its own shows the title of the plan a person accepted', async () => {
  expect(findPlanId({ actions: [{ kind: 'guidance', arguments: { plan_id: 'pp-1' } }] })).toBe('pp-1');
  const state = createDemoState();
  state.programs['peak-push'] = { id: 'peak-push', version: 1, hash: 'demo1', specYaml: PEAK, gapsSql: 'SELECT 1', datasetId: 'online_retail', createdBy: 'demo@example.com', createdAt: '2026-12-10T09:00:00Z' };
  server.use(
    http.get(`${API}/datasets/online_retail/proposals`, () => HttpResponse.json({ id: 'online_retail', state: 'ready', proposals: [], business: [{ id: 'pp-1', title: 'Warn riders before forecast traffic peaks', state: 'accepted' }, { id: 'pp-2', title: 'Other plan', state: 'example' }] })),
    ...buildDemoHandlers(API, state),
  );
  renderApp('/programs/peak-push');
  expect(await screen.findByRole('heading', { name: 'Warn riders before forecast traffic peaks' })).toBeInTheDocument();
  const what = await screen.findByRole('region', { name: 'What this program does' });
  expect(within(what).getByText('Warn riders before forecast traffic peaks.')).toBeInTheDocument();
});
