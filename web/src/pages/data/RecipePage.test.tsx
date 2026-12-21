import { screen, waitFor, within } from '@testing-library/react';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { blockVersions, errorWords, modelWords, moveLine, nextRun, personWords, plainSentence, rejectWords, scheduleWords, settingsDiff, viewBlock, type RecipeRun } from './recipeWords';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('the recipe list shows purpose, unit, the live model error and the last list size', async () => {
  renderApp('/data/olist_orders/recipes');
  const row = await screen.findByRole('link', { name: 'Busy zone-hours in the next 7 days' });
  const item = row.closest('li') as HTMLElement;
  expect(item).toHaveTextContent('Forecast');
  expect(item).toHaveTextContent('zone-hours');
  expect(item).toHaveTextContent('WAPE 18.3%');
  expect(item).toHaveTextContent('10');
});

test('the recipe page shows the live pointer, the chains of blocks with state, cost and output, and no API paths', async () => {
  renderApp('/data/olist_orders/recipes/busy-zones');
  expect(await screen.findByText(/Live: version 1, model 3/)).toBeInTheDocument();
  const score = screen.getByRole('region', { name: 'Pick targets chain' });
  const filter = within(score).getByRole('listitem', { name: 'Filter block' });
  expect(filter).toHaveTextContent('Passed');
  expect(await within(filter).findByText('Left out: 40 in cool-down, 12 opted out.')).toBeInTheDocument();
  const send = within(score).getByRole('listitem', { name: 'Send block' });
  expect(send).toHaveTextContent('Waiting for approval');
  expect(within(screen.getByRole('region', { name: 'Learn chain' })).getByRole('listitem', { name: 'Judge block' })).toHaveTextContent('WAPE 18.3%');
  expect(document.body.textContent).not.toMatch(/\/families\/|SageMaker|Step Functions|Glue/);
  within(send).getByRole('button', { name: 'Approve and send' }).click();
  await waitFor(() => expect(within(screen.getByRole('region', { name: 'Pick targets chain' })).getByRole('listitem', { name: 'Send block' })).toHaveTextContent('Kept the list; nothing was sent.'));
});

test('the changes list carries the auto-promotion line, and one click rolls back to the model it replaced', async () => {
  renderApp('/data/olist_orders/recipes/busy-zones');
  const changes = await screen.findByRole('region', { name: 'Changes' });
  expect(await within(changes).findByText(/Retrained .* now model 3\./)).toBeInTheDocument();
  within(changes).getByRole('button', { name: 'Roll back to model 2' }).click();
  expect(await within(changes).findByText('Rolled back. The next run uses the earlier version.')).toBeInTheDocument();
  await waitFor(() => expect(screen.getByText(/Live: version 1, model 2/)).toBeInTheDocument());
});

test('a proposed version shows its change in words and Accept makes it live', async () => {
  renderApp('/data/olist_orders/recipes/busy-zones?block=select');
  expect(await screen.findByText('Select, n: 10 becomes 12')).toBeInTheDocument();
  const detail = screen.getByRole('region', { name: 'Block detail' });
  expect(within(detail).getByRole('region', { name: 'Live against proposed' })).toHaveTextContent('Proposed: It picks the 12 busiest zone-hours of the week.');
  screen.getByRole('button', { name: 'Accept version 2' }).click();
  await waitFor(() => expect(screen.getByText(/Live: version 2, model 3/)).toBeInTheDocument());
});

test('a block rolls back to an earlier accepted version in one click', async () => {
  renderApp('/data/olist_orders/recipes/busy-zones?block=select');
  const versions = await screen.findByRole('region', { name: 'Block versions' });
  within(versions).getByRole('button', { name: 'Roll back to block version 1' }).click();
  expect(await within(versions).findByText('Saved as recipe version 3.')).toBeInTheDocument();
  await waitFor(() => expect(screen.getByText(/Live: version 3/)).toBeInTheDocument());
});

const run = (over: Partial<RecipeRun>): RecipeRun => ({ flow: 'score', runId: 'r', state: 'passed', recipeVersion: 1, mode: 'run', blocks: [], startedAt: '2026-12-21T02:00:00Z', ...over });

test('block states come from the run records: running, failed with its words, paused and off', () => {
  const blocks = ['score', 'store', 'monitor'] as const;
  const running = run({ state: 'running', blocks: [{ block: 'score', state: 'passed' }] });
  expect(viewBlock([running], 'score', 'store', [...blocks]).state).toBe('running');
  expect(viewBlock([running], 'score', 'monitor', [...blocks]).state).toBe('ready');
  const failed = run({ state: 'failed', error: 'undeclared read: zoneMap', blocks: [{ block: 'score', state: 'failed' }] });
  expect(viewBlock([failed], 'score', 'score', [...blocks])).toMatchObject({ state: 'failed', reason: 'Undeclared read: zoneMap' });
  expect(viewBlock([run({ state: 'failed', error: 'paused after 3 failed runs' })], 'score', 'score', [...blocks]).state).toBe('paused');
  expect(viewBlock([run({ blocks: [{ block: 'score', state: 'skipped' }] })], 'score', 'score', [...blocks]).state).toBe('off');
  expect(viewBlock([], 'score', 'score', [...blocks]).state).toBe('ready');
});

test('schedules, moves, reasons and diffs read in words', () => {
  expect(scheduleWords('weekly MON 03:00')).toBe('every Monday 03:00 UTC');
  expect(scheduleWords('none')).toBe('by hand');
  expect(nextRun('daily 02:00', new Date('2026-12-21T03:00:00Z'))?.toISOString()).toBe('2026-12-22T02:00:00.000Z');
  expect(nextRun('none', new Date())).toBeUndefined();
  expect(rejectWords({ opted_out: 12, cool_down: 40, quality: 0 })).toBe('40 in cool-down, 12 opted out');
  expect(settingsDiff({ n: 10, rule: 'peak' }, { n: 12, rule: 'peak' })).toEqual(['n: 10 becomes 12']);
  const line = moveLine({ kind: 'retire', from: { recipeVersion: 1, modelVersion: 4 }, to: { recipeVersion: 1, modelVersion: 0 }, by: 'auto', at: '2026-12-22T03:00:00Z' }, true);
  expect(line.text).toBe('Retired model 4, Tue 22 Dec, automatically.');
  expect(line.back).toEqual({ label: 'Bring back model 4', modelVersion: 4 });
  const same = { recipeVersion: 1, modelVersion: 0 };
  expect(moveLine({ kind: 'accept', from: same, to: same, by: 'you', at: '2026-12-21T03:00:00Z' }, true).back).toBeUndefined();
  const uuid = 'e4c88468-b0b1-702d-541b-77288b1ab048';
  expect(personWords(uuid, [uuid])).toBe('you');
  expect(personWords(uuid, [])).toBe('a teammate');
  expect(personWords('sam@example.com', [])).toBe('sam@example.com');
  expect(errorWords('permanent: stub: the filter failed')).toBe('Stub: the filter failed');
  expect(modelWords(0)).toBe('no trained model yet');
  expect(plainSentence('Stored 17472 scored units from ds_nyc_yellow__find_forecast.')).toBe('Stored 17,472 scored units from the forecast table.');
  expect(plainSentence('Read version 2 from 2016-12-31 23:00: 17472 zone-hours in 2016.')).toBe('Read version 2 from 2016-12-31 23:00: 17,472 zone-hours in 2016.');
  const detail = { recipe: {}, version: 1, words: [], moves: [], runs: [], live: { recipeVersion: 1, modelVersion: 1, acceptedBy: 'you', acceptedAt: '' },
    versions: [1, 2, 3].map((v) => ({ version: v, madeBy: 'you', madeHow: 'person', at: '', recipe: { blocks: { select: { version: v === 2 ? 2 : 1, settings: { n: v === 2 ? 5 : 10 } } } } })) };
  expect(blockVersions(detail, 'select').map((b) => [b.blockVersion, b.recipeVersion])).toEqual([[1, 1], [2, 2], [1, 3]]);
});
