import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeJudge, noteWords, readState, tallyFinders } from './FinderRuns';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

const run = (state: 'succeeded' | 'failed' | 'skipped' | 'running') => ({ finder: 'forecast' as const, version: 2, state });
const judge = (passed: boolean) => ({ name: 'wape_gain', value: passed ? 0.23 : 0.01, bar: 0.1, passed });
const page = (over: object) => ({ id: 'x', finder: 'forecast' as const, title: 'Forecast', runs: [], ...over });

test('a finder reads as passed, not passed, stopped, running, skipped or not run from its last run and its check', () => {
  expect(readState(page({ runs: [run('succeeded')], judge: judge(true) }))).toBe('passed');
  expect(readState(page({ runs: [run('succeeded')], judge: judge(false) }))).toBe('failed_check');
  expect(readState(page({ runs: [run('failed')] }))).toBe('stopped');
  expect(readState(page({ runs: [run('running')] }))).toBe('running');
  expect(readState(page({ runs: [run('skipped')], skip: 'No forecast: 4 weeks of data.' }))).toBe('skipped');
  expect(readState(page({ hidden: 'This data has no story member yet.' }))).toBe('not_run');
  expect(tallyFinders([page({ runs: [run('succeeded'), run('succeeded')], judge: judge(true) }), page({ runs: [run('succeeded')], judge: judge(false) }), page({ runs: [run('skipped')], skip: 's' })]))
    .toEqual({ ran: 2, passed: 1, runs: 3 });
});

test('the Models page lists the finders of every dataset with their state, beside the outcome models', async () => {
  server.use(http.get(`${API}/families/:id/models/:finder`, ({ params }) => HttpResponse.json(page({
    id: String(params.id), finder: String(params.finder),
    runs: [run(params.finder === 'segments' ? 'skipped' : 'succeeded')],
    skip: params.finder === 'segments' ? 'No groups: about 1.1 rows per customer.' : undefined,
    judge: params.finder === 'segments' ? undefined : judge(params.finder === 'forecast'),
  }))));
  renderApp('/models');
  const card = await screen.findByRole('region', { name: 'Models that find things' });
  expect(await within(card).findByText(/models passed their check/)).toHaveTextContent(/In their last run, \d+ of \d+ models passed/);
  expect((await within(card).findAllByText('Passed its check')).length).toBeGreaterThan(0);
  expect(within(card).getAllByText('Skipped').length).toBeGreaterThan(0);
  expect(within(card).getAllByText('No groups: about 1.1 rows per customer.').length).toBeGreaterThan(0);
  expect(screen.getByText(/the models that find things in each dataset/)).toBeInTheDocument();
});

test('a skipped finder shows its reason and no score, and a checked one says what its bar needs', () => {
  expect(describeJudge(page({ runs: [run('skipped')], skip: 'No groups: no customer measure varies.', judge: judge(true) }))).toBe('No groups: no customer measure varies.');
  expect(noteWords({ finder: 'anomalies', state: 'skipped', note: 'score 5.00, bar 1.00' })).toBeUndefined();
  expect(noteWords({ finder: 'anomalies', state: 'passed', note: 'score 5.00, bar 1.00' })).toBe('scored 5.00; it needs 1.00 or more');
  expect(noteWords({ finder: 'changes', state: 'passed', note: 'score 1.00, at most 1.00' })).toBe('scored 1.00; it needs 1.00 or less');
  expect(noteWords({ finder: 'segments', state: 'skipped', note: 'No groups: no customer measure varies.' })).toBe('No groups: no customer measure varies.');
});
