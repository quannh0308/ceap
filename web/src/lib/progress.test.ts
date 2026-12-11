import { computeProgress, findNextStep, type ProgressInput } from './progress';

const empty: ProgressInput = { healthy: true, datasetIds: [], confirmedDatasetIds: [], programIds: [], runs: [] };

function doneStages(input: ProgressInput): number[] {
  return computeProgress(input).filter((p) => p.done).map((p) => p.stage);
}

test('a fresh deployment has only stage 1 done', () => {
  expect(doneStages(empty)).toEqual([1]);
  expect(findNextStep(computeProgress(empty))?.link).toBe('/datasets/new');
});

test('an unhealthy API leaves stage 1 open', () => {
  expect(findNextStep(computeProgress({ ...empty, healthy: false }))?.stage).toBe(1);
});

test('a dataset without a confirmed schema points at its confirm page', () => {
  const next = findNextStep(computeProgress({ ...empty, datasetIds: ['online_retail'] }), 'online_retail');
  expect(next).toMatchObject({ stage: 3, link: '/datasets/online_retail' });
});

test('a confirmed dataset with no program points at a new goal', () => {
  const next = findNextStep(computeProgress({ ...empty, datasetIds: ['a'], confirmedDatasetIds: ['a'] }), 'a');
  expect(next).toMatchObject({ stage: 4, link: '/programs/new' });
});

test.each([
  [[], 5, '/programs/p/preview'],
  [[{ mode: 'dry_run', status: 'succeeded' }], 6, '/programs/p/actions'],
  [[{ mode: 'dry_run', status: 'succeeded' }, { mode: 'live', status: 'awaiting_approval' }], 7, '/programs/p/results'],
  [[{ mode: 'dry_run', status: 'succeeded' }, { mode: 'live', status: 'running' }], 8, '/programs/p/results'],
])('runs %j make stage %i next', (runs, stage, link) => {
  const input = { ...empty, datasetIds: ['a'], confirmedDatasetIds: ['a'], programIds: ['p'], runs };
  expect(findNextStep(computeProgress(input), 'a', 'p')).toMatchObject({ stage, link });
});

test('a succeeded live run finishes every stage', () => {
  const runs = [{ mode: 'dry_run', status: 'succeeded' }, { mode: 'live', status: 'succeeded' }];
  const progress = computeProgress({ ...empty, datasetIds: ['a'], confirmedDatasetIds: ['a'], programIds: ['p'], runs });
  expect(progress.every((p) => p.done)).toBe(true);
  expect(findNextStep(progress)).toBeNull();
});
