import { pageRoute, pageTimingBody } from './pageTiming';

test('a page is named by its route, never by an id or a query', () => {
  expect(pageRoute('')).toBe('summary');
  expect(pageRoute('/products?sort=units')).toBe('products');
  expect(pageRoute('/models/ideas')).toBe('models/ideas');
  expect(pageRoute('/recipes/retail-repeat-buyers')).toBe('recipes/recipe');
  expect(pageRoute('/details/tables')).toBe('details/tables');
  expect(pageRoute('/somewhere/else')).toBeUndefined();
});

test('a slow page report carries the route name and the time, nothing else', () => {
  expect(Object.keys(pageTimingBody('products', 13078.4)).sort()).toEqual(['ms', 'page']);
  expect(pageTimingBody('products', 13078.4)).toEqual({ page: 'products', ms: 13078 });
});
