import { describeJoins } from './GroupRoles';

test('a story join reads with its column pairs, and a found link without pairs reads as before', () => {
  expect(describeJoins({ dataset: 'depots', column: 'a, b', overlap: 0, nameMatch: 0, source: 'join', joins: [{ column: 'from_depot', other: 'depot_code' }, { column: 'to_depot', other: 'depot_code' }] }))
    .toBe('from_depot = depot_code, to_depot = depot_code');
  expect(describeJoins({ dataset: 'x', column: 'id', overlap: 0.8, nameMatch: 0.5, source: 'found' })).toBeUndefined();
});
