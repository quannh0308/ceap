import { count } from '../../lib/format';
import type { Tone } from '../../ui/Chip';
import type { Claim, GoalProposal } from './briefQueries';

export const VERDICTS: Record<string, { label: string; tone: Tone }> = {
  confirmed: { label: 'Confirmed', tone: 'success' },
  contradicted: { label: 'Contradicted', tone: 'error' },
  cannot_test: { label: 'Cannot check', tone: 'neutral' },
};

export const KINDS: Record<string, string> = { definition: 'About the data', goal: 'Goal', limit: 'Limit' };

export const SOURCES: Record<string, { label: string; tone: Tone }> = {
  brief: { label: 'From your brief', tone: 'primary' },
  data: { label: 'Found in the data', tone: 'neutral' },
  both: { label: 'Brief and data agree', tone: 'success' },
};

export const PROPOSAL_STATES: Record<string, { label: string; tone: Tone }> = {
  open: { label: 'Waiting for you', tone: 'warning' },
  accepted: { label: 'Accepted', tone: 'success' },
  edited: { label: 'Edited', tone: 'primary' },
  rejected: { label: 'Rejected', tone: 'neutral' },
};

export const OUTCOME_STATES: Record<string, string> = {
  built_in: 'CEAP already learns this outcome',
  learnable: 'CEAP is learning this outcome',
  learned: 'CEAP learned this outcome',
  cannot_learn: 'CEAP cannot learn this outcome yet',
  failed: 'The outcome did not pass its checks',
};

export const DECIDERS: Record<string, string> = {
  model: 'A learned model ranks the records',
  rule: 'The simple rule ranks the records',
  none: 'Nothing ranks the records yet',
};

export const DECISIONS: Record<string, string> = { accept: 'Accepted', edit: 'Edited', reject: 'Rejected' };

export const BRIEF_EXAMPLE =
  'customer_id is one person. We want more reviews on products with none. Ask weekly at most.';

export function describeMode(mode: string): string {
  return mode === 'brief'
    ? 'CEAP read your brief, checked each statement against the data, and put your goals first.'
    : 'No brief yet, so CEAP proposes goals from the data alone and states what it assumes.';
}

export function describeNumbers(c: Claim): string | undefined {
  const nums = c.check.numbers;
  if (nums.length === 0) return undefined;
  return nums.map((n) => `${n.name}: ${count(n.value)}`).join(' \u00b7 ');
}

export function describeOutcome(p: GoalProposal): string {
  const o = p.outcome;
  const state = OUTCOME_STATES[o.state] ?? o.state;
  const counted = o.examples !== undefined && o.positives !== undefined ? ` (${count(o.positives)} of ${count(o.examples)} records)` : '';
  return `${o.label}. ${state}${counted}${o.reason ? `: ${o.reason}` : ''}.`;
}

export function countOpen(proposals?: GoalProposal[]): string | undefined {
  const n = proposals?.filter((p) => p.state === 'open').length ?? 0;
  return n > 0 ? `${count(n)} open` : undefined;
}

export function countClaims(claims: Claim[]): string {
  const wrong = claims.filter((c) => c.check.result === 'contradicted').length;
  const base = `${count(claims.length)} ${claims.length === 1 ? 'statement' : 'statements'}`;
  return wrong > 0 ? `${base}, ${count(wrong)} contradicted by the data` : base;
}
