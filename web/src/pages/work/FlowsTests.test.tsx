import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { buildDemoFlows } from '../../demo/flows';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeChanges, listWaiting, stepState } from './flowWords';
import { VIEW_KEY } from './Flows';
import type { Flow } from './queries';

useMockServer();

beforeEach(() => {
  localStorage.removeItem(VIEW_KEY);
  server.use(...buildDemoHandlers(API));
});

const failed: Flow['steps'] = [{ name: 'Send the list', state: 'done', text: 'Sent 0, 0 deferred by the daily limits, 30 failed, 0 dropped as opted out.' }];

test('test recipe flows fold under Test recipes and never reach the headline or the waiting list', async () => {
  const flows = buildDemoFlows('olist_orders');
  const live = flows.flows.find((f) => f.state === 'live')!;
  const real: Flow = { ...live, id: 'recipe-score:real', title: 'Busy zone-hours: pick targets', steps: [{ name: 'Measure the result', state: 'done', text: 'Practice.' }] };
  const test: Flow = { ...live, id: 'recipe-score:s50s', title: 'Busy zone-hours: pick targets', test: true, steps: [...failed, { name: 'Accept it', state: 'waiting_for_you' }] };
  expect(describeChanges([real, test])).toBe('');
  expect(listWaiting([real, test])).toEqual([]);
  server.use(http.get(`${API}/families/:id/flows`, () => HttpResponse.json({ ...flows, flows: [real, test] })));
  renderApp('/data/olist_orders/pipeline');
  const fold = (await screen.findByText('Test and hidden recipes (1 flow)')).closest('details')!;
  expect(fold).not.toHaveAttribute('open');
  expect(within(fold).getByRole('region', { name: 'Busy zone-hours: pick targets' })).toHaveTextContent('all 30 sends failed');
  expect(screen.getAllByRole('region', { name: 'Busy zone-hours: pick targets' })).toHaveLength(2);
});

test('a step whose block lost to its baseline reads Worse than baseline from its verdict, not from its words', () => {
  const words = 'The picked zone-hours were 10.7% faster than the slowest zone-hours of the same hour last week.';
  expect(stepState({ name: 'Measure the result', state: 'done', text: words, verdict: 'lost' })).toEqual({ label: 'Worse than baseline', tone: 'waiting' });
  expect(stepState({ name: 'Measure the result', state: 'done', text: words, verdict: 'beat' })).toEqual({ label: 'Done', tone: 'done' });
  expect(stepState({ name: 'Measure the result', state: 'done', text: words })).toEqual({ label: 'Done', tone: 'done' });
});

