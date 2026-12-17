import { render, screen } from '@testing-library/react';
import { describeLoad, describeStep, LoadTimes } from './LoadTimes';

const steps = [
  { step: 'copy', state: 'done', seconds: 56, costUsd: 0.08, source: 'state_times' },
  { step: 'ingest', state: 'done', seconds: 1759, expectedSeconds: 6780, rows: 962681221, costUsd: 1.08, source: 'glue_job_run' },
  { step: 'profile', state: 'done', seconds: 1226, expectedSeconds: 6780, waitedSeconds: 240, rows: 962681221, costUsd: 0.45, source: 'glue_job_run' },
  { step: 'mining', state: 'not_recorded', seconds: 0 },
];
const first = { dataset: 'nyc_yellow', version: 1, rows: 962681221, wallSeconds: 4305, waitSeconds: 1264, costUsd: 1.61, recorded: true, running: false, steps };

test('the load line gives the wall time, rows, cost and the estimate', () => {
  expect(describeLoad('First load', first)).toBe('First load: 1 h 12 min for 962,681,221 rows, about $1.61. The estimate for load and profile was 3 h 46 min.');
  expect(describeLoad('First load (v1)', { ...first, recorded: false })).toBe('First load (v1): times are not recorded for this version.');
});

test('each step says how long it took, or why it has no time', () => {
  expect(describeStep(steps[2])).toBe('20 min, waited 4 min for a free Glue slot');
  expect(describeStep({ step: 'profile', state: 'running', seconds: 840, expectedSeconds: 6780 })).toBe('running for 14 min (estimate 1 h 53 min)');
  expect(describeStep({ step: 'profile', state: 'running', seconds: 7000, expectedSeconds: 6780, timeoutSeconds: 13560 }))
    .toBe('running for 1 h 57 min (taking longer than the estimate; it stops at 3 h 46 min)');
  expect(describeStep({ step: 'checks', state: 'skipped', seconds: 0, reason: 'the budget gate refused it' })).toBe('skipped: the budget gate refused it');
  expect(describeStep({ step: 'checks', state: 'done', seconds: 300, runs: 2 })).toBe('5 min, ran 2 times; the latest took 5 min');
});

test('the summary shows one line and a closed fold with one row per step', () => {
  render(<LoadTimes timing={{ first, tables: [{ dataset: 'nyc_yellow', firstVersion: 1, latestVersion: 1, firstSeconds: 4305, latestSeconds: 4305 }] }} />);
  const section = screen.getByRole('region', { name: 'How long the load took' });
  expect(section).toHaveTextContent('First load (v1): 1 h 12 min');
  expect(section.querySelector('details')?.open).toBe(false);
  expect(section.querySelectorAll('tbody tr')).toHaveLength(5);
  expect(section).toHaveTextContent('Waiting and start-up21 min');
});

test('a family loaded before times were kept says so in one line, and shows the latest recorded load', () => {
  const old = { ...first, recorded: false };
  const { unmount } = render(<LoadTimes timing={{ first: old, latest: { ...old, version: 2 }, tables: [] }} />);
  expect(screen.getByRole('region', { name: 'How long the load took' })).toHaveTextContent('Load times are not recorded for v1 to v2');
  unmount();
  render(<LoadTimes timing={{ first: old, latest: { ...first, version: 2 }, tables: [] }} />);
  expect(screen.getByText(/How long each step took/)).toHaveTextContent('(v2)');
});
