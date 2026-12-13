import { expect, test } from 'vitest';
import { createDemoState } from './handlers';
import { buildPaysimInsights, buildPaysimRuns, PAYSIM_RECORDED_AT } from './paysim';
import { buildDemoReadout } from './readouts';
import { seedDemoRuns } from './runs';

test('the bank walkthrough comes from one recorded run on the PaySim fixture', () => {
  const state = seedDemoRuns(createDemoState());
  const [practice, live] = buildPaysimRuns();
  expect(PAYSIM_RECORDED_AT).toMatch(/^2026-12-13T/);
  expect(state.datasets.paysim.rowCount).toBe(5000);
  expect([practice.mode, live.mode]).toEqual(['dry_run', 'live']);
  expect(live.counts?.gaps).toBe(live.preview?.gapsFound);
  expect(state.programs['fraud-check'].datasetId).toBe('paysim');
  expect(buildDemoReadout('fraud-check').metric).toBe('loss_vs_holdout');
  expect(buildPaysimInsights().findings.length).toBeGreaterThan(0);
});

test('the recording holds no dev ids, test names or account numbers', () => {
  const text = JSON.stringify([buildPaysimRuns(), buildPaysimInsights(), createDemoState().datasets.paysim]);
  expect(text).not.toMatch(/smoke|arn:|amazonaws|\d{12}"/);
});
