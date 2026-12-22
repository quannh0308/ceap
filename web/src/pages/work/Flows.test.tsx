import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { buildDemoFlows } from '../../demo/flows';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeChanges, describeCost, describeFailures, describeLast, describeSeconds, describeTypical, plainStepText, stepState } from './flowWords';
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
