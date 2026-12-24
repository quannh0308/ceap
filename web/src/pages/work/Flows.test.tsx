import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { buildDemoFlows, pickRecipeFlow } from '../../demo/flows';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeChanges, describeTriggers, describeCost, describeFailures, describeLast, describeSeconds, describeTypical, plainStepText, stepState } from './flowWords';
import { VIEW_KEY } from './Flows';
import type { Flow } from './queries';

useMockServer();

beforeEach(() => {
  localStorage.removeItem(VIEW_KEY);
  server.use(...buildDemoHandlers(API));
});

test('the Pipeline tab draws live flows first, then the proposed ones dashed with their decision', async () => {
  const { container } = renderApp('/data/olist_orders/pipeline');
  const newData = await screen.findByRole('region', { name: 'When new data lands' });
  expect(newData).toHaveTextContent('typical 8 min');
  expect(newData).toHaveTextContent('0.21 USD a run');
  expect(within(newData).getByRole('link', { name: 'See times per step' })).toHaveAttribute('href', '/data/olist_orders#load-times');
  const campaign = screen.getByRole('region', { name: 'Weekly review' });
  const first = within(campaign).getAllByRole('listitem')[0];
  expect(first).toHaveTextContent('Waiting for you');
  expect(within(first).getByRole('link', { name: /Approve the run/ })).toHaveAttribute('href', '/programs/catalog-fill');
  const proposed = screen.getByRole('region', { name: 'Write status columns on every record' });
  expect(proposed).toHaveClass('flow-proposed');
  expect(within(proposed).getByRole('link', { name: 'Waits for you: Turn on in Actions' })).toHaveAttribute('href', '/data/olist_orders/actions');
  expect(screen.getByRole('link', { name: '1 more in Proposals and Actions' })).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('the engineer view shows AWS names only when the server sent them, and the choice persists', async () => {
  renderApp('/data/olist_orders/pipeline');
  const newData = await screen.findByRole('region', { name: 'When new data lands' });
  expect(newData).not.toHaveTextContent('ceap-demo-ingest');
  await userEvent.click(screen.getAllByRole('button', { name: 'Engineer view' })[0]);
  expect(screen.getByRole('region', { name: 'When new data lands' })).toHaveTextContent('ceap-demo-ingest');
  expect(localStorage.getItem(VIEW_KEY)).toBe('engineer');
});

test('with no engineer fields there is no toggle', async () => {
  server.use(http.get(`${API}/families/:id/flows`, () => HttpResponse.json({ ...buildDemoFlows('olist_orders'), engineer: false })));
  renderApp('/data/olist_orders/pipeline');
  await screen.findByRole('region', { name: 'When new data lands' });
  expect(screen.queryByRole('group', { name: 'View' })).toBeNull();
});

test('with the drawings app off each flow is a plain ordered list', async () => {
  server.use(http.get(`${API}/apps`, () => HttpResponse.json({ items: [{ id: 'drawings', disabled: true, version: '1.0.0', summary: '', runtime: 'declarative', provides: {}, permissions: [], installed: false }] })));
  const { container } = renderApp('/data/olist_orders/pipeline');
  await screen.findByRole('region', { name: 'When new data lands' });
  expect(await screen.findAllByRole('group', { name: /Steps of/ })).not.toHaveLength(0);
  await vi.waitFor(() => expect(container.querySelector('.cd-plain')).not.toBeNull());
  expect(container.querySelector('.cd-legend')).toBeNull();
});

const flow = (over: Partial<Flow>): Flow => ({ id: 'f', kind: 'campaign', state: 'live', title: 'Weekly review', triggers: [], steps: [], drift: false, running: false, slower: false, ...over });

test('the words for times, costs and changes', () => {
  expect([describeSeconds(30), describeSeconds(540), describeSeconds(7500), describeSeconds(7200)]).toEqual(['30 s', '9 min', '2 h 5 min', '2 h']);
  expect(describeLast(flow({ lastRun: { runId: 'r', at: '2026-12-15T09:00:04Z', result: 'succeeded', seconds: 540, waitedSeconds: 1260, source: 'run_record' } })))
    .toBe('last 15 Dec 2026, 09:00 UTC, done in 9 min, waited 21 min for approval');
  expect(describeLast(flow({ lastRun: { runId: 'r', at: '2026-12-15T09:00:04Z', result: 'running', runningSeconds: 1200, source: 'execution' }, slower: true }))).toBe('running for 20 min, slower than usual');
  expect(describeTypical(flow({ lastRun: { runId: 'r', at: 'x', result: 'succeeded', source: 'execution' } }))).toBe('too few runs for a typical time');
  expect(describeCost(flow({ cost: { perRunUsd: 0.03, perMonthUsd: 0.004, source: 'job_run', estimate: true } }))).toBe('0.03 USD a run, under 0.01 USD a month (estimate), measured from the job run');
  expect(describeChanges([flow({ steps: [{ name: 'Send the ask', state: 'running' }, { name: 'Record results', state: 'not_started' }] }), flow({ title: 'When new data lands', steps: [{ name: 'Check the data', state: 'failed' }] })]))
    .toBe('Weekly review: Send the ask is running. When new data lands: Check the data failed.');
});

test('a step the server calls done shows Failed when every send failed, and Measuring while it still measures', () => {
  const steps: Flow['steps'] = [
    { name: 'Send the list', state: 'done', text: 'Sent 0, 0 deferred by the daily limits, 30 failed, 0 dropped as opted out.' },
    { name: 'Measure the result', state: 'done', text: 'measuring, 0 of 28 days' },
    { name: 'Send again', state: 'done', text: 'Sent 20, 0 deferred by the daily limits, 5 failed, 0 dropped as opted out.' },
  ];
  expect(stepState(steps[0])).toEqual({ label: 'Failed', tone: 'failed' });
  expect(stepState(steps[1])).toEqual({ label: 'Measuring', tone: 'running' });
  expect(stepState(steps[2])).toEqual({ label: 'Some failed', tone: 'waiting' });
  expect(describeFailures(steps[0])).toBe('Send the list: all 30 sends failed, so nobody got this list.');
  expect(describeFailures(steps[2])).toBe('Send again: 5 of 25 sends failed.');
  expect(describeFailures(steps[1])).toBeUndefined();
});

test('a step line reads lag maps, table names and person ids in words', () => {
  expect(plainStepText('Forecast features are built per fold in train: lags map[1-7:[7 14 28] 8-14:[14 21 28]], calendar and holidays.'))
    .toBe('Forecast features are built per fold in train: past values (for days 1 to 7 the same hour 7, 14 and 28 days earlier; for days 8 to 14 the same hour 14, 21 and 28 days earlier), calendar and holidays.');
  expect(plainStepText('Read ceap.a CEAP table, version 2.')).toBe('Read your data table, version 2.');
  expect(plainStepText('Model version 2 is the champion now (accept by e4c88468-b0b1-702d-541b-77288b1ab048).')).toBe('Model version 2 is the champion now (accepted on the recipe page).');
});

test('the Pipeline tab warns the owner when a flow sent nothing, with no Done tick on that step', async () => {
  const flows = buildDemoFlows('olist_orders');
  const live = flows.flows.find((f) => f.state === 'live')!;
  const sendFlow: Flow = { ...live, id: 'recipe-score:x', title: 'Pick targets', steps: [
    { name: 'Send the list', state: 'done', text: 'Sent 0, 0 deferred by the daily limits, 30 failed, 0 dropped as opted out.' },
    { name: 'Measure the result', state: 'done', text: 'measuring, 0 of 28 days' },
  ] };
  server.use(http.get(`${API}/families/:id/flows`, () => HttpResponse.json({ ...flows, flows: [sendFlow] })));
  renderApp('/data/olist_orders/pipeline');
  const region = await screen.findByRole('region', { name: 'Pick targets' });
  expect(within(region).getByRole('alert')).toHaveTextContent('Send the list: all 30 sends failed, so nobody got this list.');
  const [send, measure] = within(region).getAllByRole('listitem');
  expect(send).toHaveTextContent('Failed');
  expect(send).not.toHaveTextContent('Done');
  expect(measure).toHaveTextContent('Measuring');
  expect(measure).toHaveTextContent('Still measuring: 0 of 28 days.');
});

test('a recipe flow opens with its verdict, names its model, draws its funnel and stages, and ticks a practice send honestly', async () => {
  const { container } = renderApp('/data/olist_orders/pipeline');
  const flow = await screen.findByRole('region', { name: 'Slowest orders a day: pick targets' });
  expect(within(flow).getByRole('status')).toHaveTextContent("Practice run of 22 Dec 2026: worse than the baseline. Don't send yet");
  expect(within(flow).getByRole('link', { name: 'model version 2' })).toHaveAttribute('href', '/data/olist_orders/recipes/slow-orders?block=train');
  const funnel = within(flow).getByRole('list', { name: /Counts of/ });
  expect(funnel).toHaveTextContent('17,472 scored');
  expect(funnel).toHaveTextContent('15,190 kept');
  expect(funnel).toHaveTextContent('2,282 set aside: break the rule "items is at least 2"');
  expect(funnel).toHaveTextContent('140 picked');
  expect(funnel).toHaveTextContent('280 on the list');
  expect(funnel).toHaveTextContent('140 picked + 140 held back to measure');
  const stages = within(flow).getByRole('list', { name: /Steps of/ });
  expect(within(stages).getAllByRole('heading').map((h) => h.textContent)).toEqual(['Score', 'Choose', 'Send and measure']);
  expect(stages).toHaveTextContent('Practice: nothing sent');
  expect(flow).toHaveTextContent('Past runs: 22 Dec: practice, picked 140, worse than the baseline · 21 Dec: practice, failed');
  expect(within(flow).queryByRole('link', { name: 'Console' })).toBeNull();
  expect(flow).not.toHaveTextContent('ceap-demo-blockrun');
  await expectNoSeriousIssues(container);
});

test('the engineer view of a recipe flow shows what ran each step, its rows, time, cost and record', async () => {
  localStorage.setItem(VIEW_KEY, 'engineer');
  renderApp('/data/olist_orders/pipeline');
  const flow = await screen.findByRole('region', { name: 'Slowest orders a day: pick targets' });
  const table = within(flow).getByRole('table');
  const filter = within(table).getByRole('row', { name: /Drop who may not be asked/ });
  expect(filter).toHaveTextContent('ceap-demo-blockrun');
  expect(filter).toHaveTextContent('17,472 in, 15,190 out, 2,282 set aside');
  expect(within(filter).getByRole('link', { name: 'Run record' })).toHaveAttribute('href', '/data/olist_orders/recipes/slow-orders?block=filter&run=r-demo-2');
  const measure = within(table).getByRole('row', { name: /Measure the result/ });
  expect(measure).toHaveTextContent('ceap-demo-recipe');
  expect(within(table).getByRole('row', { name: /Score each order/ })).toHaveTextContent('ds_demo__scores_slow_orders');
});

test('a recipe flow whose record lacks the new fields draws without them', async () => {
  const base = buildDemoFlows('olist_orders');
  const bare = { ...pickRecipeFlow('olist_orders'), verdict: undefined, model: undefined, history: undefined };
  bare.steps = bare.steps.map((s) => ({ name: s.name, state: s.state, group: s.group }));
  server.use(http.get(`${API}/families/:id/flows`, () => HttpResponse.json({ ...base, flows: [bare] })));
  localStorage.setItem(VIEW_KEY, 'engineer');
  renderApp('/data/olist_orders/pipeline');
  const flow = await screen.findByRole('region', { name: 'Slowest orders a day: pick targets' });
  expect(within(flow).queryByRole('status')).toBeNull();
  expect(within(flow).queryByRole('list', { name: /Counts of/ })).toBeNull();
  expect(flow).not.toHaveTextContent('Past runs');
  expect(within(flow).getByRole('table')).toHaveTextContent('—');
});

test('triggers read as one sentence: the ones that are on, then the ones that are off', () => {
  const f = { triggers: [{ words: 'Every day 02:00 UTC', enabled: false }, { words: 'When you press Run', enabled: true }] } as Flow;
  expect(describeTriggers(f)).toBe('When you press Run; off: every day 02:00 UTC');
});
