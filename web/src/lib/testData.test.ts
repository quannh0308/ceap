import { filterTestData, isTestId, preferRealIds } from './testData';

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
