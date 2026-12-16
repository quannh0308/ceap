import { describeColumnFacts, emptyShare, isAllUnique } from './ColumnRows';
import type { ColumnProfile } from './schemaForm';

const base: ColumnProfile = { name: 'order_id', type: 'string', rowCount: 10, nullCount: 0, nonNullCount: 10, distinctCount: 9, min: null, max: null, mean: null, topValues: [{ value: 'a', count: 1 }, { value: 'b', count: 1 }], masked: false };

test('a column whose most common value appears once is all unique, even when the distinct count is an estimate', () => {
  expect(isAllUnique(base)).toBe(true);
  expect(describeColumnFacts(base)[0]).toBe('All values unique: no value repeats, so no value chart (9 different values).');
  expect(isAllUnique({ ...base, topValues: [{ value: 'a', count: 2 }] })).toBe(false);
  expect(isAllUnique({ ...base, topValues: null, distinctCount: 10 })).toBe(true);
  expect(isAllUnique({ ...base, histogram: { low: 0, high: 1, counts: [1], below: 0, above: 0, empty: 0 } })).toBe(false);
  expect(isAllUnique({ ...base, nonNullCount: 1 })).toBe(false);
  expect(emptyShare({ ...base, nullCount: 5 })).toBe(0.5);
  expect(emptyShare(undefined)).toBe(0);
});
