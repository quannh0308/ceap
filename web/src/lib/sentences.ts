import type { components } from '../api/schema';
import type { GoalSpec } from './goal';
import { count, points } from './format';
import { label } from './words';
import { plainWords } from './plainWords';

type Preview = components['schemas']['Preview'];
type RunCounts = components['schemas']['RunCounts'];
type Readout = components['schemas']['Readout'];

export interface Segment {
  key: string;
  label: string;
  count: number;
}

const GOALS: Record<string, string> = {
  answered: 'should get an answer',
  description_present_and_correct: 'should have a correct description',
  loss_vs_holdout: 'should be checked for fraud',
  time_to_fix: 'should load in full',
};

const RESULTS: Record<string, string> = {
  answered: 'Asked records got an answer',
  description_present_and_correct: 'Records CEAP worked on got a correct description',
};

export function subjectNoun(subject?: string): string {
  const words = plainWords(subject ?? 'record').replace(/[_-]+/g, ' ').trim().toLowerCase();
  return words.replace(/\s+id$/, '') || 'record';
}

export function goalTitle(spec: GoalSpec): string {
  if (spec.title) return plainWords(spec.title);
  const goal = GOALS[spec.success ?? ''] ?? 'should meet its goal';
  return `Every ${subjectNoun(spec.subject)} ${goal}`;
}

function sum(values: Record<string, number>, skip: string[] = []): number {
  return Object.entries(values).reduce((n, [k, v]) => (skip.includes(k) ? n : n + v), 0);
}

export function buildEligibleSegments(preview: Preview): Segment[] {
  const acted = sum(preview.proposed, ['none']);
  const none = preview.proposed.none ?? 0;
  const control = Math.max(0, preview.eligibleGaps - acted - none);
  return [
    { key: 'acted', label: 'CEAP acts', count: acted },
    { key: 'none', label: label('none'), count: none },
    { key: 'holdout', label: label('holdout'), count: control },
  ].filter((s) => s.count > 0);
}

export function buildActedSegments(preview: Preview, counts: RunCounts): Segment[] {
  const acted = sum(preview.proposed, ['none']);
  const done = [
    { key: 'executed', label: label('executed'), count: counts.executed },
    { key: 'deferred', label: label('deferred'), count: counts.deferred },
    { key: 'allowed', label: label('allowed'), count: counts.allowed },
    { key: 'failed', label: label('failed'), count: counts.failed },
  ];
  const rest = Math.max(0, acted - done.reduce((n, s) => n + s.count, 0));
  return [...done, { key: 'chosen', label: 'Not decided yet', count: rest }].filter((s) => s.count > 0);
}

export function eligibleHeading(preview: Preview): string {
  return `All ${count(preview.eligibleGaps)} records CEAP could act on`;
}

export function actedHeading(preview: Preview): string {
  return `Of the ${count(sum(preview.proposed, ['none']))} CEAP acted on`;
}

export function countNotEligible(preview: Preview): number {
  return Math.max(0, preview.gapsFound - preview.eligibleGaps);
}

export function describeFunnel(preview: Preview): string {
  const acted = sum(preview.proposed, ['none']);
  return `${count(preview.datasetRows)} rows, ${count(preview.gapsFound)} missing, ${count(preview.eligibleGaps)} can act, ${count(acted)} acted on`;
}

function describeFraud(fraud: NonNullable<Readout['fraud']>): string {
  return `Loss per 1,000 payments was ${count(fraud.treated.lossPer1000)} with CEAP and ${count(fraud.holdout.lossPer1000)} in the control group.`;
}

function simulatedLead(readout: Readout): string {
  return readout.replayed ? 'Simulated answers, replayed and not real: ' : '';
}

export function resultSentence(readout: Readout): string | null {
  if (readout.fraud) return describeFraud(readout.fraud);
  if (!readout.uplift || readout.status !== 'ok') return null;
  const lead = RESULTS[readout.metric] ?? 'Records CEAP acted on met the goal';
  const { abs, ci95 } = readout.uplift;
  const direction = abs >= 0 ? 'more' : 'less';
  const range = `(${Math.round(ci95[0] * 100)} to ${Math.round(ci95[1] * 100)} points)`;
  const chance = ci95[0] <= 0 && ci95[1] >= 0 ? ' The difference may be chance.' : '';
  return `${simulatedLead(readout)}${lead} ${points(abs)} ${direction} often than the control group ${range}.${chance}`;
}

export function waitingSentence(readout: Readout, minOutcomes = 30): string {
  const { treated, holdout } = readout.arms;
  const have = `${count(treated.outcomes)} acted-on and ${count(holdout.outcomes)} control-group outcomes are in`;
  return `Outcomes arrive after each run\u2019s wait time (7 days for descriptions, 14 for answers). ${have}; the first result shows after ${minOutcomes} of each.`;
}

export function deliverySentence(delivery: NonNullable<Readout['delivery']>): string {
  const { handedOff, sent, skipped, failed, unknown, pending, receiptDays } = delivery;
  const parts = [`${count(sent)} sent`, `${count(skipped)} skipped`, `${count(failed)} failed`];
  if (unknown > 0) parts.push(`${count(unknown)} unknown (no receipt within ${receiptDays} days)`);
  if (pending > 0) parts.push(`${count(pending)} still waiting for a receipt`);
  return `Handed ${count(handedOff)} to your campaign tool: ${parts.join(', ')}. Only sent ones count as acted on.`;
}

function money(v: number): string {
  return v.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
}

export function valueSentence(value: NonNullable<Readout['value']>, minSubjects = 30): string {
  const { treated, holdout, diff, ci95, windowDays } = value;
  const after = windowDays > 0 ? ` in the ${windowDays} days after` : '';
  const direction = diff >= 0 ? 'more' : 'less';
  const chance = ci95[0] <= 0 && ci95[1] >= 0 ? ' The difference may be chance.' : '';
  const small = Math.min(treated.subjects, holdout.subjects) < minSubjects ? ` Based on ${count(treated.subjects)} acted-on and ${count(holdout.subjects)} control-group customers, a small sample.` : '';
  return `Acted-on customers averaged ${money(treated.mean)} against ${money(holdout.mean)} for the control group${after}: ${money(Math.abs(diff))} ${direction} (${money(ci95[0])} to ${money(ci95[1])}).${chance}${small}`;
}
