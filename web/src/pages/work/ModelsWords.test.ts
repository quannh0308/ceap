import { groupStake, plainHealth } from './ModelsPage';
import { describeHit, matchModels, mergeHits } from './GoTo';

test('the monitor line reads in words: a test shift, a drift score with its line once, columns as words', () => {
  expect(plainHealth('Watch (planted: +5 days on days_to_delivery for orders in SP): PSI 0.390, then PSI 0.172.'))
    .toBe('Watch (a test shift CEAP added on purpose: +5 days on days to delivery for orders in SP): drift score 0.390 (0.2 or more counts as drifted), then drift score 0.172.');
  expect(plainHealth('Watch on data version 108 (planted: a test copy where CEAP added 5 days to the days from purchase to delivery on purpose): flagged'))
    .toBe('Watch on data version 108 (a test copy where CEAP added 5 days to the days from purchase to delivery on purpose): flagged');
});

test('search finds a model by its outcome and family, names no raw id, and puts test copies last', () => {
  const row = { ref: 'taxi-tip@nyc_yellow', name: 'Taxi tip', outcome: 'an outcome of each taxi ride', family: 'nyc_yellow', verdict: 'In use', link: '/data/nyc_yellow/brain' };
  const models = matchModels([row as never], 'taxi');
  expect(models).toEqual([{ kind: 'model', id: 'taxi-tip@nyc_yellow', label: 'Taxi tip', note: 'on NYC Yellow', to: '/data/nyc_yellow/brain' }]);
  const hits = mergeHits([{ kind: 'dataset', id: 'cube_taxi_probe', label: 'cube_taxi_probe', to: '/data/cube_taxi_probe' }, { kind: 'dataset', id: 'taxi_zones', label: 'taxi_zones', to: '/data/taxi_zones' }], models);
  expect(hits.map((h) => h.id)).toEqual(['taxi_zones', 'taxi-tip@nyc_yellow', 'cube_taxi_probe']);
  expect(describeHit(hits[0])).toBe('');
  expect(describeHit(hits[2])).toBe('Test data');
  expect(describeHit({ kind: 'program', id: 'p', label: 'p', note: 'on nyc_yellow', to: '/' })).toBe('on NYC Yellow');
});

test('a unit with nothing at stake says why in words', () => {
  expect(groupStake('nothing counted')).toBe('nothing at stake yet: no action uses these models');
  expect(groupStake('about 12.5 outcomes')).toBe('about 12.5 outcomes');
});
