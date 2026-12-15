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
  both: { label: 'Brief and data', tone: 'primary' },
};

export const PROPOSAL_STATES: Record<string, { label: string; tone: Tone }> = {
  open: { label: 'Waiting for you', tone: 'warning' },
  accepted: { label: 'Accepted', tone: 'success' },
  edited: { label: 'Edited', tone: 'primary' },
  rejected: { label: 'Rejected', tone: 'neutral' },
};

export const OUTCOME_STATES: Record<string, string> = {
  built_in: "CEAP's models already learn this outcome",
  learnable: "CEAP's models are learning this outcome",
  learned: "CEAP's models learned this outcome",
  cannot_learn: "CEAP's models cannot learn this outcome yet",
  failed: 'The outcome did not pass its checks',
};

export const LIMIT_STATES: Record<string, { label: string; tone: Tone }> = {
  applied: { label: 'Applied', tone: 'success' },
  pending: { label: 'Cannot apply yet', tone: 'warning' },
  none: { label: 'Does not apply here', tone: 'neutral' },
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

export function baseRate(positives: number, examples: number): string {
  return `${((positives / examples) * 100).toFixed(1)}%`;
}

const BY_APP = / app does\b/;

function nameOutcomeState(o: GoalProposal['outcome']): string {
  if (BY_APP.test(o.reason ?? '')) return "An app learns this outcome, not CEAP's own models";
  return OUTCOME_STATES[o.state] ?? o.state;
}

export function describeOutcome(p: GoalProposal): string {
  const o = p.outcome;
  const state = nameOutcomeState(o);
  const counted = o.examples && o.positives !== undefined && !o.reason?.includes('positives in')
    ? ` (${count(o.positives)} positives in ${count(o.examples)} examples, base rate ${baseRate(o.positives, o.examples)}${o.basis ? `, ${o.basis}` : ''})`
    : '';
  return `${o.label}. ${state}${counted}${o.reason ? `: ${o.reason}` : ''}.`;
}

type Limit = GoalProposal['limits'][number];

export function describeLimit(l: Limit): { label: string; tone: Tone; reason?: string } {
  if (!l.enforced) return { ...LIMIT_STATES.pending, reason: l.reason };
  if (l.applies === false) return { ...LIMIT_STATES.none, reason: 'no campaign in this proposal' };
  return { ...LIMIT_STATES.applied, reason: l.reason };
}

export function limitVerdict(c: Claim): { label: string; tone: Tone } {
  return c.check.result === 'confirmed' ? LIMIT_STATES.applied : LIMIT_STATES.pending;
}

export function cadenceChoices(p: GoalProposal): { value: string; breaks?: string }[] {
  const weekly = p.limits.find((l) => l.enforced && l.setting === 'cadence' && l.value === 'weekly');
  return [{ value: 'daily', breaks: weekly?.text }, { value: 'weekly' }];
}

export function describeShared(p: GoalProposal): string | undefined {
  const others = p.sharedWith ?? [];
  if (others.length === 0) return undefined;
  return `The same action also serves ${others.map((t) => `"${t}"`).join(' and ')}. Accepting either starts it once.`;
}

export function startedTitles(d: GoalProposal['decisions'][number], p: GoalProposal): string[] {
  if (d.startedTitles && d.startedTitles.length > 0) return d.startedTitles;
  return (d.started ?? []).map((id) => p.actions.find((a) => a.id === id)?.title ?? id);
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
