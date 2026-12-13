import { expect, test } from 'vitest';
import { createDemoState } from './handlers';
import { seedDemoRuns } from './runs';

test('seedDemoRuns adds finished runs for three programs without moving the run counter', () => {
  const state = seedDemoRuns(createDemoState());
  const runs = Object.values(state.runs);
  expect(runs.map((r) => r.programId).sort()).toEqual(['catalog-fill', 'catalog-fill', 'fraud-check', 'fraud-check', 'review-request']);
  expect(runs.every((r) => r.status === 'succeeded')).toBe(true);
  expect(state.nextRun).toBe(0);
});

test('seedDemoRuns keeps seeded ids apart from the ids new demo runs get', () => {
  const state = seedDemoRuns(createDemoState());
  expect(Object.keys(state.runs).every((id) => id.startsWith('r-seed-'))).toBe(true);
});
