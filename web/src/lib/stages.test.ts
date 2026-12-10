import { findStage, STAGES } from './stages';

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
