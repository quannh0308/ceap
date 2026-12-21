import { filterTestData, isTestCopy, isTestId, preferRealIds } from './testData';

test.each([
  ['smoke_retail_1', true],
  ['smoke-catalog-fill', true],
  ['smokehouse', false],
  ['online_retail', false],
])('isTestId(%s) is %s', (id, test) => {
  expect(isTestId(id)).toBe(test);
});

test('filterTestData hides smoke ids unless asked and deletes nothing', () => {
  const items = [{ id: 'smoke_a' }, { id: 'b' }];
  expect(filterTestData(items, false)).toEqual([{ id: 'b' }]);
  expect(filterTestData(items, true)).toEqual(items);
  expect(items).toHaveLength(2);
});

test('preferRealIds falls back to test ids when nothing else exists', () => {
  expect(preferRealIds(['smoke_a', 'b'])).toEqual(['b']);
  expect(preferRealIds(['smoke_a'])).toEqual(['smoke_a']);
});

test.each([
  ['tlc_slice', false],
  ['tlc_yellow', false],
  ['cube_taxi_probe', true],
  ['upload_gate', true],
  ['tlc_zones', false],
  ['tlc_2024_01', false],
  ['nyc_yellow', false],
])('isTestCopy(%s) is %s: a lookup, a monthly source load or a taxi copy with its own brief is real data', (id, copy) => {
  expect(isTestCopy(id)).toBe(copy);
});
