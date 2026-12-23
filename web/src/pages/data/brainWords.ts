import { rankLine } from '../../lib/rankWhy';
import { count, percent, sentence } from '../../lib/format';
import type { Tone } from '../../ui/Chip';
import type { DataBrain, Driver, LearnedModel, SuggestedAction } from './homeQueries';
import { plainWords } from '../../lib/plainWords';

export const MODEL_STATES: Record<string, { label: string; tone: Tone; text: string }> = {
  champion: { label: 'In use', tone: 'success', text: 'CEAP uses it to rank actions.' },
  rejected: { label: 'Not used', tone: 'warning', text: 'It did not meet the promotion bar, so CEAP keeps the rule.' },
  training: { label: 'Learning', tone: 'primary', text: 'CEAP is learning this now.' },
  no_labels: { label: 'Needs more data', tone: 'neutral', text: 'CEAP needs real outcomes before it can learn this.' },
  failed_checks: { label: 'Failed checks', tone: 'warning', text: 'The labels failed a check, so CEAP did not train a model and keeps the simple rule.' },
  by_app: { label: 'An app learns this', tone: 'primary', text: 'An app learns this outcome with its own model, not the models on this page.' },
  refused: { label: 'Cannot test fairly', tone: 'warning', text: 'This label cannot be tested fairly on this data.' },
  suggested: { label: 'Suggested', tone: 'primary', text: 'CEAP found this outcome in the data. Nothing learns until a person accepts it.' },
};

export const LOOP_STATES: Record<string, { label: string; tone: Tone }> = {
  done: { label: 'Done', tone: 'success' },
  running: { label: 'Running', tone: 'primary' },
  waiting: { label: 'Waiting', tone: 'neutral' },
  blocked: { label: 'Blocked', tone: 'warning' },
};

const REASON_STATES = new Set(['no_labels', 'failed_checks', 'by_app', 'refused', 'suggested']);

const LIKELY: Record<string, string> = { up: 'more likely', down: 'less likely' };
const ARROW_SIGNS: Record<string, string> = { up: '\u2191', down: '\u2193', mixed: '\u2195' };

const OUTCOME_NOUNS: Record<string, string> = { review: 'reviews', photo: 'photos', answer: 'answers' };

const BAR = 'the bar is 10% more';
const MIN_GAIN = 0.1;

const MEASURE_HINTS: Record<string, string> = {
  'AUC, model vs rule': 'How often a record with the outcome ranks above one without: 0.5 is a coin flip, 1 is perfect.',
  'Top-10% gain over the rule': 'Extra positive labels in its top 10% over the rule\u2019s top 10%: it must reach +10% to be used.',
  'Calibration error': 'Average gap between the calibrated chance and the observed rate over 10 bins: at most 0.05 to be used.',
};

const MODEL_FOR: Record<string, string> = { 'segment-': 'repurchase' };

export function describeArrow(driver: Driver): { arrow: string; words: string } {
  const dir = driver.direction ?? 'mixed';
  const arrow = ARROW_SIGNS[dir] ?? ARROW_SIGNS.mixed;
  const likely = LIKELY[dir];
  if (!likely || driver.feature.endsWith('_code')) return { arrow, words: `${driver.label} \u2192 depends on the value` };
  if (driver.feature.startsWith('c_')) return { arrow, words: `A more common ${driver.feature.slice(2)} value \u2192 ${likely}` };
  return { arrow, words: `More ${driver.label.charAt(0).toLowerCase()}${driver.label.slice(1)} \u2192 ${likely}` };
}

export function roundAbout(n: number): number {
  if (n < 100) return Math.round(n);
  const step = 10 ** (Math.floor(Math.log10(n)) - 1);
  return Math.round(n / step) * step;
}

export function describeVerdict(model: LearnedModel): string | undefined {
  if (model.gainAtTop === undefined) return undefined;
  const noun = model.outcomeNoun ?? 'outcomes';
  const share = percent(Math.abs(model.gainAtTop));
  if (model.state === 'champion') return `Good enough to use: finds ${share} more ${noun} than the rule; ${BAR}.`;
  if (model.gainAtTop < 0) return `Not used: finds ${share} fewer ${noun} than the rule; ${BAR}.`;
  if (model.gainAtTop >= MIN_GAIN) return `Not used: finds ${share} more ${noun} than the rule, but it did not meet the promotion bar (${nameFailure(model)}).`;
  return `Not used: finds only ${share} more ${noun} than the rule; ${BAR}.`;
}

function nameFailure(model: LearnedModel): string {
  const reason = model.reason ?? '';
  return reason.includes(': ') ? reason.slice(reason.lastIndexOf(': ') + 2) : reason || 'see the measures';
}

export function shortRule(model: LearnedModel): string {
  return (model.ruleLabel ?? 'the simple rule').split(',')[0].toLowerCase();
}

function nameUnit(model: LearnedModel): string {
  return model.entity === 'order' ? 'orders' : 'examples';
}

export function describeSplit(model: LearnedModel): string | undefined {
  if (model.ruleExamples === undefined || model.examples <= model.ruleExamples) return undefined;
  const unit = nameUnit(model);
  return `Learned from ${count(model.ruleExamples)} ${unit}, tested on ${count(model.examples - model.ruleExamples)} newer ${unit}.`;
}

export function describeRuleUse(model: LearnedModel): string | undefined {
  if (model.decider !== 'rule') return undefined;
  return `CEAP uses the simple rule here: ${model.ruleLabel ?? 'the simple rule'}.`;
}

export function describeUseLine(model: LearnedModel): string | undefined {
  return model.use?.state === 'not_used' ? undefined : model.use?.text;
}

function describeRanked(model: LearnedModel): string {
  if (model.use?.state === 'not_used') return model.use.text;
  return describeVerdict(model) ?? MODEL_STATES[model.state].text;
}

/** refusedChip is the chip of a model whose last run CEAP refused, so it reads as refused, not as a model that lost to the rule. */
export function refusedChip(model: LearnedModel): { label: string; tone: Tone } | undefined {
  if (model.card?.state !== 'refused') return undefined;
  return { label: /positives/.test(model.card.reason ?? '') ? 'Refused: too few positives' : 'Refused', tone: 'warning' };
}

export function describeModel(model: LearnedModel): string {
  if (refusedChip(model)) return 'CEAP refused the run, so nothing learns it until the data holds enough examples.';
  if (model.state === 'rejected' || model.state === 'champion') return describeRanked(model);
  if (model.reason && REASON_STATES.has(model.state)) return sentence(model.reason);
  return MODEL_STATES[model.state]?.text ?? model.state;
}

const ENTITY_NOUNS: Record<string, string> = { order: 'orders', transaction: 'transactions', account: 'accounts', loan: 'loans', customer: 'customers' };

export function describeLabelCount(model: LearnedModel): string | undefined {
  if (model.examples <= 0) return undefined;
  const noun = ENTITY_NOUNS[model.entity ?? ''] ?? 'examples';
  const rows = model.card?.population ? ` on the rows where ${model.card.population}` : '';
  return plainWords(`Labels in this data: ${count(model.positives)} of ${count(model.examples)} ${noun}${rows} have this outcome (${percent(model.positives / model.examples)}).`);
}

/** describeLabelDrivers names the drivers the outcome is defined from: they follow from the label, so they explain nothing. */
export function describeLabelDrivers(drivers: Driver[]): string | undefined {
  const names = drivers.filter((d) => d.fromLabel).map((d) => d.feature.replace(/^[a-z]_/, ''));
  if (names.length === 0) return undefined;
  if (names.length === 1) return `Left out of what moves it: ${names[0]}. The outcome is defined from it, so it follows from the label and explains nothing.`;
  return `Left out of what moves it: ${names.join(', ')}. The outcome is defined from them, so they follow from the label and explain nothing.`;
}

export function describeBandCaption(model: LearnedModel): string {
  const n = model.ruleExamples === undefined ? '' : `, measured on the ${count(model.ruleExamples)} ${nameUnit(model)} CEAP learned from`;
  return `Outcome rate by rule band${n}`;
}

export function countTreated(action: SuggestedAction): number {
  return action.count - Math.round(action.count * (action.holdout ?? 0));
}

export function describeExpected(action: SuggestedAction): string | undefined {
  if (action.expectedValue === undefined) return undefined;
  const noun = action.outcomeUnit ?? OUTCOME_NOUNS[action.ask ?? ''] ?? 'good outcomes';
  return `Expected outcomes: about ${count(roundAbout(action.expectedValue))} ${noun}`;
}

export function describeArithmetic(action: SuggestedAction): string | undefined {
  if (action.expectedValue === undefined || action.chance === undefined) return undefined;
  const about = `about ${count(roundAbout(action.expectedValue))}`;
  const held = action.count - countTreated(action);
  if (held > 0) return `${count(countTreated(action))} ${action.unit} get the ask (${count(action.count)} minus ${count(held)} kept as the control group) \u00d7 ${percent(action.chance)} = ${about}`;
  return `${count(action.count)} ${action.unit} \u00d7 ${percent(action.chance)} = ${about}`;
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

export function findModel(action: SuggestedAction, models: LearnedModel[]): LearnedModel | undefined {
  const prefix = Object.keys(MODEL_FOR).find((p) => action.id.startsWith(p));
  return models.find((m) => (prefix !== undefined && MODEL_FOR[prefix] === m.name)
    || action.model === `${m.name}@${m.version}`
    || (action.decider === 'rule' && action.model === `rule: ${m.ruleLabel}`));
}

export function listUsers(model: LearnedModel, actions: SuggestedAction[]): SuggestedAction[] {
  if (model.actionIds) return actions.filter((a) => model.actionIds?.includes(a.id));
  return actions.filter((a) => findModel(a, [model])?.name === model.name);
}

function nameList(action: SuggestedAction): string {
  return action.kind === 'check' ? 'check' : 'list';
}

const NOTHING_LEARNED: Record<string, string> = {
  data_request: 'Nothing to learn for a data request: ranked by how many records it fixes.',
  status_columns: 'Nothing to learn here: CEAP writes these on every record.',
};

export function describeLearning(action: SuggestedAction, models: LearnedModel[]): string {
  const model = findModel(action, models);
  if (!model) return NOTHING_LEARNED[action.kind] ?? 'CEAP has not learned this kind of action yet: ranked by how many it reaches.';
  const tested = `CEAP tested a model for ${model.outcomeNoun ?? 'this outcome'}`;
  if (model.decider === 'rule' || model.state === 'rejected') return `${tested}; it did not meet the promotion bar, so this ${nameList(action)} uses the rule (${shortRule(model)}).`;
  return `${tested}; it beat the simple rule, so the model sets the chance.`;
}

function describeWait(blocked: string): string {
  return blocked.startsWith('No email or phone column') ? 'there is a contact column' : blocked.replace(/\.$/, '').toLowerCase();
}

export function describeRank(action: SuggestedAction, position: number): string {
  const expected = describeExpected(action)?.replace('Expected outcomes: about ', '');
  const by = expected ? `its expected outcomes of ${expected}` : `its reach of ${count(action.count)} ${action.unit}`;
  if (action.state === 'blocked') return rankLine(position, [`it can't start until ${describeWait(action.blocked ?? '')}`, `once it can, it would rank by ${by}`]);
  if (action.id === 'request-contact') return rankLine(position, ['every campaign waits on it']);
  if (action.state === 'running' || action.state === 'done') return rankLine(position, ['it is already on']);
  return rankLine(position, [`by ${by}`]);
}

export function describeActStep(actions: SuggestedAction[]): { state: string; note?: string } {
  const on = actions.filter((a) => a.state === 'running' || a.state === 'done');
  const checks = actions.filter((a) => a.kind === 'check' && a.state === 'suggested').length;
  const parts = on.map((a) => (a.kind === 'status_columns' ? 'Status columns on' : `${a.title}: on`));
  if (checks > 0) parts.push(`${count(checks)} ${checks === 1 ? 'check' : 'checks'} suggested`);
  return { state: on.length > 0 ? 'done' : 'waiting', note: parts.length > 0 ? parts.join('; ') : undefined };
}

export function describeLearned(model: LearnedModel, action?: SuggestedAction): string | undefined {
  const bands = model.bands ?? [];
  if (bands.length < 2) return undefined;
  const top = bands.reduce((a, b) => (b.rate > a.rate ? b : a));
  const rest = bands.filter((b) => b !== top).map((b) => b.rate);
  const low = percent(Math.min(...rest));
  const high = percent(Math.max(...rest));
  const range = low === high ? low : `${low} to ${high}`;
  const lead = `${nameUnit(model).replace(/^./, (c) => c.toUpperCase())} ${top.label}: ${model.outcome.toLowerCase()} ${percent(top.rate)} of the time, against ${range} for the others.`;
  if (!action) return lead;
  return `${lead} CEAP uses this to watch ${count(action.count)} open ${action.unit}.`;
}

export function countInUse(brain?: DataBrain): string | undefined {
  const n = brain?.models.filter((m) => m.state === 'champion' && (!m.use || m.use.state === 'in_use')).length ?? 0;
  return n > 0 ? `${count(n)} in use` : undefined;
}

export function nameLearnButton(brain: DataBrain, busy: boolean): string {
  if (busy) return 'Learning\u2026';
  return brain.state === 'not_set_up' ? 'Start learning' : 'Learn again';
}

export function isLearning(brain?: DataBrain): boolean {
  return brain?.state === 'learning' || (brain?.models.some((m) => m.state === 'training' || m.card?.state === 'running') ?? false);
}

function describeAuc(model: LearnedModel): string | undefined {
  if (model.auc === undefined) return undefined;
  return `${model.auc.toFixed(2)} vs ${model.ruleAuc?.toFixed(2) ?? '\u2013'}`;
}

export function hintMeasure(name: string): string | undefined {
  return MEASURE_HINTS[name];
}

function listSplit(model: LearnedModel): [string, string][] {
  const train = model.ruleExamples;
  if (train === undefined || model.examples <= train) return [];
  return [['Learned from', count(train)], ['Tested on, newer', count(model.examples - train)]];
}

function nameDecider(model: LearnedModel): string | undefined {
  if (model.decider === undefined) return undefined;
  return model.decider === 'rule' ? 'The rule, with band rates' : 'The model';
}

export function listMeasures(model: LearnedModel): [string, string][] {
  const rows: [string, string | undefined][] = [
    ['Simple rule', model.ruleLabel],
    ['Decided by', nameDecider(model)],
    ...listSplit(model),
    ['All examples', count(model.examples)],
    ['With the outcome', `${count(model.positives)} (${percent(model.examples > 0 ? model.positives / model.examples : 0)})`],
    ['AUC, model vs rule', describeAuc(model)],
    ['Top-10% gain over the rule', model.gainAtTop === undefined ? undefined : `${model.gainAtTop >= 0 ? '+' : ''}${percent(model.gainAtTop)}`],
    ['Calibration error', model.calibration?.toFixed(3)],
    ['Version', model.version === undefined ? undefined : String(model.version)],
  ];
  return rows.filter((r): r is [string, string] => r[1] !== undefined);
}

export function hintRisk(decider?: string): string {
  if (decider === 'model') return 'Chance of a 1 or 2 star review on this product\u2019s open orders, set by the champion model';
  return 'Bad-review rate of similar reviewed orders (rule band), not a calibrated chance';
}

export function describeRisk(risk: number): { label: string; tone: Tone } {
  if (risk >= 0.25) return { label: `High ${percent(risk)}`, tone: 'error' };
  if (risk >= 0.12) return { label: `Medium ${percent(risk)}`, tone: 'warning' };
  return { label: `Low ${percent(risk)}`, tone: 'neutral' };
}
