import { count, percent } from '../../lib/format';
import type { Tone } from '../../ui/Chip';
import type { DataBrain, Driver, LearnedModel, SuggestedAction } from './homeQueries';

export const MODEL_STATES: Record<string, { label: string; tone: Tone; text: string }> = {
  champion: { label: 'In use', tone: 'success', text: 'CEAP uses it to rank actions.' },
  rejected: { label: 'Not used', tone: 'warning', text: 'It did not beat the simple rule, so CEAP keeps the rule.' },
  training: { label: 'Learning', tone: 'primary', text: 'CEAP is learning this now.' },
  no_labels: { label: 'Waiting for outcomes', tone: 'neutral', text: 'CEAP needs real outcomes before it can learn this.' },
};

export const LOOP_STATES: Record<string, { label: string; tone: Tone }> = {
  done: { label: 'Done', tone: 'success' },
  running: { label: 'Running', tone: 'primary' },
  waiting: { label: 'Waiting', tone: 'neutral' },
  blocked: { label: 'Blocked', tone: 'warning' },
};

const ARROWS: Record<string, { arrow: string; words: string }> = {
  up: { arrow: '\u2191', words: 'raises the chance' },
  down: { arrow: '\u2193', words: 'lowers the chance' },
  mixed: { arrow: '\u2195', words: 'moves it both ways' },
};

const OUTCOME_NOUNS: Record<string, string> = { review: 'reviews', photo: 'photos', answer: 'answers' };

export function describeArrow(driver: Driver): { arrow: string; words: string } {
  return ARROWS[driver.direction ?? 'mixed'] ?? ARROWS.mixed;
}

export function roundAbout(n: number): number {
  if (n < 100) return Math.round(n);
  const step = 10 ** (Math.floor(Math.log10(n)) - 1);
  return Math.round(n / step) * step;
}

export function describeLift(model: LearnedModel): string | undefined {
  if (model.liftAtTop === undefined) return undefined;
  const times = 1 + model.liftAtTop;
  if (times < 1.05) return 'Its top 10% is no better than the simple rule yet.';
  const what = model.outcomeNoun ? ` ${model.outcomeNoun}` : '';
  return `Its top 10% catches ${times.toFixed(1)}x as many${what} as the simple rule\u2019s top 10%.`;
}

export function shortRule(model: LearnedModel): string {
  return (model.ruleLabel ?? 'the simple rule').split(',')[0].toLowerCase();
}

export function describeLoss(model: LearnedModel): string {
  const rule = `Not better enough than the rule (${shortRule(model)})`;
  if (model.liftAtTop === undefined) return `${rule}.`;
  const noun = model.outcomeNoun ?? 'outcomes';
  const share = percent(Math.abs(model.liftAtTop));
  const finds = model.liftAtTop >= 0 ? `${share} more` : `${share} fewer`;
  return `${rule}: its top 10% finds ${finds} ${noun}; it needs 10%.`;
}

function nameUnit(model: LearnedModel): string {
  return model.entity === 'order' ? 'orders' : 'examples';
}

export function describeRuleUse(model: LearnedModel): string | undefined {
  if (model.decider !== 'rule') return undefined;
  const measured = model.ruleExamples === undefined ? '' : `, measured on ${count(model.ruleExamples)} ${nameUnit(model)}`;
  return `CEAP uses the rule here: ${model.ruleLabel ?? 'the simple rule'}${measured}.`;
}

export function describeModel(model: LearnedModel): string {
  if (model.state === 'rejected') return describeLoss(model);
  if (model.state === 'champion') return describeLift(model) ?? MODEL_STATES.champion.text;
  if (model.reason && model.state === 'no_labels') return model.reason;
  return MODEL_STATES[model.state]?.text ?? model.state;
}

export function describeExpected(action: SuggestedAction): string | undefined {
  if (action.expectedValue === undefined) return undefined;
  const noun = action.outcomeUnit ?? OUTCOME_NOUNS[action.ask ?? ''] ?? 'good outcomes';
  return `About ${count(roundAbout(action.expectedValue))} ${noun} expected`;
}

export function describeChance(action: SuggestedAction): string | undefined {
  if (action.chance === undefined) return undefined;
  const each = action.unit === 'people' ? 'per person' : 'each';
  return `${percent(action.chance)} chance ${each}`;
}

export function describeSource(action: SuggestedAction): string {
  if (action.decider === 'rule' && action.model) return `decided by the ${action.model}`;
  return 'from what CEAP learned';
}

export const NOT_LEARNED = 'Ranked by reach until CEAP has learned this.';

export function countInUse(brain?: DataBrain): string | undefined {
  const n = brain?.models.filter((m) => m.state === 'champion').length ?? 0;
  return n > 0 ? `${count(n)} in use` : undefined;
}

export function nameLearnButton(brain: DataBrain, busy: boolean): string {
  if (busy) return 'Learning\u2026';
  return brain.state === 'not_set_up' ? 'Start learning' : 'Learn again';
}

export function isLearning(brain?: DataBrain): boolean {
  return brain?.state === 'learning' || (brain?.models.some((m) => m.state === 'training') ?? false);
}

function describeAuc(model: LearnedModel): string | undefined {
  if (model.auc === undefined) return undefined;
  return `${model.auc.toFixed(2)} vs ${model.ruleAuc?.toFixed(2) ?? '\u2013'}`;
}

export function listMeasures(model: LearnedModel): [string, string][] {
  const rows: [string, string | undefined][] = [
    ['Simple rule', model.ruleLabel],
    ['Decided by', model.decider === undefined ? undefined : model.decider === 'rule' ? 'The rule, calibrated by band' : 'The model'],
    ['Examples', count(model.examples)],
    ['With the outcome', `${count(model.positives)} (${percent(model.examples > 0 ? model.positives / model.examples : 0)})`],
    ['AUC, model vs rule', describeAuc(model)],
    ['Top 10% lift over the rule', model.liftAtTop === undefined ? undefined : `${model.liftAtTop >= 0 ? '+' : ''}${percent(model.liftAtTop)}`],
    ['Calibration gap', model.calibration?.toFixed(3)],
    ['Version', model.version === undefined ? undefined : String(model.version)],
  ];
  return rows.filter((r): r is [string, string] => r[1] !== undefined);
}

export const RISK_HINT = 'Chance of a 1 or 2 star review on this product\u2019s open orders, from what CEAP learned';

export function describeRisk(risk: number): { label: string; tone: Tone } {
  if (risk >= 0.25) return { label: `High ${percent(risk)}`, tone: 'error' };
  if (risk >= 0.12) return { label: `Medium ${percent(risk)}`, tone: 'warning' };
  return { label: `Low ${percent(risk)}`, tone: 'neutral' };
}
