import { buildStageLink, findStage, STAGES } from './stages';

test('there are 8 onboarding stages', () => {
  expect(STAGES).toHaveLength(8);
});

test.each([
  ['/', 1],
  ['/datasets', 2],
  ['/datasets/new', 2],
  ['/datasets/online_retail', 3],
  ['/programs', 4],
  ['/programs/new', 4],
  ['/programs/catalog-fill/preview', 5],
  ['/programs/catalog-fill/actions', 6],
  ['/runs/r-demo-001', 7],
  ['/programs/catalog-fill/results', 8],
])('findStage(%s) is %i', (path, stage) => {
  expect(findStage(path)).toBe(stage);
});

test('findStage has no stage for the tokens page', () => {
  expect(findStage('/tokens')).toBeNull();
});

test.each([
  [1, '/datasets', '/'],
  [2, '/', '/datasets/new'],
  [3, '/', '/datasets'],
  [4, '/programs/catalog-fill/preview', '/programs'],
  [5, '/', '/programs'],
  [5, '/programs/catalog-fill/actions', '/programs/catalog-fill/preview'],
  [6, '/programs/catalog-fill/preview', '/programs/catalog-fill/actions'],
  [8, '/programs/catalog-fill/preview', '/programs/catalog-fill/results'],
])('buildStageLink(%i, %s) is %s', (stage, path, link) => {
  expect(buildStageLink(stage, path)).toBe(link);
});

test.each([
  ['/', 'online_retail', '/datasets/online_retail'],
  ['/datasets/olist_orders', 'online_retail', '/datasets/olist_orders'],
  ['/datasets/new', 'online_retail', '/datasets/online_retail'],
  ['/datasets/new', undefined, '/datasets'],
])('stage 3 from %s with newest %s links to %s', (path, newest, link) => {
  expect(buildStageLink(3, path, newest)).toBe(link);
});
