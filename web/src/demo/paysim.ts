import type { components } from '../api/schema';
import recording from './paysim.json';

type Dataset = components['schemas']['Dataset'];
type ColumnProfile = components['schemas']['ColumnProfile'];
type Insights = components['schemas']['DatasetInsights'];
type Run = components['schemas']['Run'];
type Readout = components['schemas']['Readout'];

export const PAYSIM_RECORDED_AT = recording.recordedAt;
export const PAYSIM_RUN_IDS = { dryRun: 'r-seed-bank-practice', liveRun: 'r-seed-bank-live' } as const;

export function buildPaysimDataset(): Dataset {
  return structuredClone(recording.dataset) as Dataset;
}

export function buildPaysimColumns(): ColumnProfile[] {
  return structuredClone(recording.profile.columns) as ColumnProfile[];
}

export function buildPaysimInsights(): Insights {
  return structuredClone(recording.insights) as Insights;
}

export function buildPaysimReadout(): Readout {
  return structuredClone(recording.readout) as Readout;
}

export function buildPaysimRuns(): Run[] {
  const dry = { ...structuredClone(recording.dryRun), runId: PAYSIM_RUN_IDS.dryRun } as Run;
  const live = { ...structuredClone(recording.liveRun), runId: PAYSIM_RUN_IDS.liveRun } as Run;
  return [dry, live];
}
