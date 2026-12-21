import { count, percent } from '../lib/format';
import type { components } from '../api/schema';

export type Recipe = components['schemas']['Recipe'];
export type ModelTrust = components['schemas']['ModelTrust'];
type Span = components['schemas']['RowSpan'];

const MAX_CALIBRATION = 0.05;

function isProgramModel(recipe?: Recipe): boolean {
  return recipe?.path === 'program' || recipe?.path === 'sagemaker';
}

export function describeTrust(recipe?: Recipe, trust?: ModelTrust): string {
  if (!recipe && !trust) return 'How this version was made is not recorded: it was trained before CEAP kept that record.';
  const failed = (trust?.checks ?? []).filter((c) => !c.passed);
  if (failed.length > 0) return `Not trusted: ${failed.map((c) => `${c.name} check failed (${c.detail})`).join('; ')}.`;
  return describeCalibrated(trust?.calibrationAfter, isProgramModel(recipe));
}

function describeCalibrated(after: number | undefined, ranked: boolean): string {
  if (after === undefined) return 'Trust: passed all label checks; not trained, so no calibration yet.';
  if (ranked) return `Trust: passed all label checks; scores are ranked raw; calibration error after calibration ${after.toFixed(3)} (used only to promote).`;
  if (after > MAX_CALIBRATION) return `Trust: passed all label checks, but chances are off by ${after.toFixed(3)} after calibration.`;
  return `Trust: passed all label checks; chances are calibrated (calibration error ${after.toFixed(3)}).`;
}

export function nameBaseline(recipe?: Recipe): string {
  return isProgramModel(recipe) ? recipe?.rule?.name ?? 'the baseline' : 'the rule';
}

function formatSigned(n: number): string {
  return `${n >= 0 ? '+' : ''}${percent(n)}`;
}

export function listIntervals(recipe?: Recipe, trust?: ModelTrust): [string, string][] {
  const i = trust?.intervals;
  if (!i) return [];
  const over = nameBaseline(recipe);
  const rows: [string, string | undefined][] = [
    ['AUC, 95% interval', i.auc && `${i.auc.low.toFixed(2)} to ${i.auc.high.toFixed(2)}`],
    [`AUC gap over ${over}, 95% interval`, i.aucGap && `${i.aucGap.low.toFixed(3)} to ${i.aucGap.high.toFixed(3)}`],
    [`Top-10% gain over ${over}, 95% interval`, i.gainAtTop && `${formatSigned(i.gainAtTop.low)} to ${formatSigned(i.gainAtTop.high)}`],
  ];
  return rows.filter((r): r is [string, string] => r[1] !== undefined);
}

function describeSpan(span?: Span): string | undefined {
  if (!span) return undefined;
  const range = span.from && span.to ? `, ${span.from.slice(0, 10)} to ${span.to.slice(0, 10)}` : '';
  return `${count(span.rows)} examples${range}`;
}

function describeData(recipe: Recipe): string | undefined {
  if (!recipe.data?.length) return undefined;
  return recipe.data.map((d) => `${d.dataset} v${d.version}${d.snapshot === undefined ? '' : ` (snapshot ${d.snapshot})`}`).join(', ');
}

function describeCalibration(trust?: ModelTrust): string | undefined {
  if (!trust?.calibrationMethod) return undefined;
  const ece = `calibration error ${trust.calibrationBefore?.toFixed(3)} \u2192 ${trust.calibrationAfter?.toFixed(3)}`;
  return `${trust.calibrationMethod}; ${ece}; Brier score ${trust.brierBefore?.toFixed(3)} \u2192 ${trust.brierAfter?.toFixed(3)}`;
}

function describeJudge(recipe: Recipe): string | undefined {
  const j = recipe.judge;
  if (!j) return undefined;
  const bar = j.measure === 'gainAtBudget' ? `gain at budget ${count(j.budget ?? 0)} over the champion at least ${j.minGainAtBudget}` : `top-10% gain over the rule at least ${percent(j.minGainAtTop ?? 0)}, AUC gap low end above ${j.minGapLow ?? 0}`;
  return `${bar}; calibration error at most ${j.maxCalibration}; ${count(j.draws ?? 0)} bootstrap draws`;
}

function describeCode(recipe: Recipe): string | undefined {
  const c = recipe.code;
  return c && `git ${c.gitSha}, XGBoost ${c.xgboost}, Python ${c.python}, NumPy ${c.numpy}`;
}

function describeRule(recipe: Recipe): string | undefined {
  const r = recipe.rule;
  return r?.name && (r.version === undefined ? r.name : `${r.name} (version ${r.version})`);
}

function keep(rows: [string, string | undefined][]): [string, string][] {
  return rows.filter((r): r is [string, string] => r[1] !== undefined && r[1] !== '');
}

function listSource(recipe: Recipe): [string, string | undefined][] {
  const label = recipe.label;
  return [
    ['Training path', isProgramModel(recipe) ? 'A program model' : 'The brain'],
    ['Data read', describeData(recipe)],
    ['Features', recipe.features && `${count(recipe.features.length)}: ${recipe.features.join(', ')}`],
    ['Label', label?.definition],
    ['Known selection bias', label?.bias],
  ];
}

function listSplitRows(recipe: Recipe): [string, string | undefined][] {
  const split = recipe.split;
  return [
    ['Split', split?.rule],
    ['Test set starts', split?.cutoff?.slice(0, 10)],
    ['Train split', describeSpan(split?.train)],
    ['Calibration slice', describeSpan(split?.calibration)],
    ['Test set', describeSpan(split?.test)],
  ];
}

function describeWeight(recipe: Recipe): string | undefined {
  const weight = recipe.classWeight?.scalePosWeight;
  return weight === undefined ? undefined : `scale_pos_weight ${weight}`;
}

function listSettings(recipe: Recipe, trust?: ModelTrust): [string, string | undefined][] {
  const settings = Object.entries(recipe.hyperparameters ?? {}).map(([k, v]) => `${k} ${String(v)}`).join(', ');
  return [
    ['Base rate', trust?.baseRate === undefined ? undefined : percent(trust.baseRate)],
    ['Class weighting', describeWeight(recipe)],
    ['Hyperparameters', settings],
    ['Seed', recipe.seed === undefined ? undefined : String(recipe.seed)],
    ['Rule baseline', describeRule(recipe)],
    ['Promotion bar', describeJudge(recipe)],
    ['Calibration', describeCalibration(trust)],
    ['Code', describeCode(recipe)],
  ];
}

export function listRecipe(recipe: Recipe, trust?: ModelTrust): [string, string][] {
  return keep([...listSource(recipe), ...listSplitRows(recipe), ...listSettings(recipe, trust)]);
}
