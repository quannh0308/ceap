import { expect, test } from 'vitest';
import type { RecipeRun } from './recipeWords';
import { viewBlock } from './recipeWords';
import { modelFact } from './Recipes';

const blocks = ['data', 'features', 'target', 'train', 'judge'] as const;

function failedRun(error?: string): RecipeRun {
  return {
    runId: 'r-1', flow: 'train', mode: 'full', state: 'failed', recipeVersion: 1, startedAt: '2026-12-25T17:00:00Z', error,
    blocks: [{ block: 'data', state: 'passed' }, { block: 'features', state: 'passed' }],
  } as RecipeRun;
}

test('a failed run that recorded no failed block shows its reason on the first block it did not reach', () => {
  const runs = [failedRun('The train window has 248 positives and 2,748 negatives; it needs 500 of each')];
  const target = viewBlock(runs, 'train', 'target', [...blocks]);
  expect(target.state).toBe('failed');
  expect(target.reason).toContain('248 positives');
  expect(viewBlock(runs, 'train', 'train', [...blocks]).state).toBe('ready');
  expect(viewBlock(runs, 'train', 'data', [...blocks]).state).toBe('passed');
});

test('a failed run with no error still says it failed', () => {
  expect(viewBlock([failedRun()], 'train', 'target', [...blocks]).reason).toMatch(/failed/i);
});

test('a stopped run shows Stopped, with its reason, on the first block it did not reach', () => {
  const apiWords = 'This run was stopped before it finished. The blocks after the last one shown did not run.';
  const run = { ...failedRun(apiWords), state: 'stopped', endedAt: '2026-12-25T17:05:00Z' } as RecipeRun;
  const target = viewBlock([run], 'train', 'target', [...blocks]);
  expect(target.state).toBe('stopped');
  expect(target.reason).toBe(apiWords);
  expect(target.run?.endedAt).toBe('2026-12-25T17:05:00Z');
  expect(viewBlock([run], 'train', 'train', [...blocks]).state).toBe('ready');
});

test('only a measure where lower is better is labelled a model error', () => {
  expect(modelFact({ recipeId: 'a', title: 'a', purpose: 'classify', championMetric: 'it ranks 57 of 100 pairs the right way round' }).label).toBe('Live model');
  expect(modelFact({ recipeId: 'a', title: 'a', purpose: 'forecast', championMetric: 'WAPE 11.2% on rides, days 1-7' }).label).toBe('Live model error');
});
