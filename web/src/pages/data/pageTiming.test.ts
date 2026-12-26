import { globalRoute, pageRoute, pageTimingBody } from './pageTiming';
import { findSlowPageItems } from '../Attention';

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

test('a page outside any family is named by its first path part only', () => {
  expect(globalRoute('/')).toBe('home');
  expect(globalRoute('/models')).toBe('models');
  expect(globalRoute('/models/x/health')).toBeUndefined();
  expect(globalRoute('/data/olist_orders')).toBeUndefined();
  expect(globalRoute('/data')).toBe('data');
});

test('a slow global page shows on Home as CEAP\'s to fix, by its route and time only', () => {
  const [item] = findSlowPageItems([{ page: 'models', ms: 7512, at: '2026-12-23T01:10:00Z' }]);
  expect(item.text).toBe("The Models page took 7.5 s to load on 23 Dec 01:10 UTC, over the 5 s a page may take: CEAP's to fix.");
  expect(item.to).toBe('/models');
});

test('a stored read over its budget says the read and its own budget', () => {
  const [item] = findSlowPageItems([{ page: 'models-read', ms: 5412, at: '2026-12-26T02:10:00Z' }]);
  expect(item.text).toBe("The Models list read took 5.4 s on 26 Dec 02:10 UTC, over the 1.5 s a stored read may take: CEAP's to fix.");
  expect(item.to).toBe('/models');
});
