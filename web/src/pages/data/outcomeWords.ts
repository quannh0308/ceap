import type { components } from '../../api/schema';
import { count, money, percent, sentence } from '../../lib/format';
import { plainWords } from '../../lib/plainWords';

export type OutcomeCard = components['schemas']['OutcomeCard'];
export type OutcomeWindow = components['schemas']['OutcomeWindow'];

const WINDOW_NAMES: Record<string, string> = { train: 'Train', calibration: 'Calibration', test: 'Test (never sampled)' };

export function nameWindow(w: OutcomeWindow): string {
  return WINDOW_NAMES[w.window] ?? w.window;
}

/** rate keeps two decimals under 1 percent, where a rare outcome lives. */
export function rate(v: number): string {
  return v > 0 && v < 0.01 ? (v * 100).toFixed(2) + '%' : percent(v);
}

/** fine keeps three decimals, for base rates whose small moves decide calibration. */
function fine(v: number): string {
  return (v * 100).toFixed(3) + '%';
}

export function describeShare(w: OutcomeWindow): string {
  const rows = w.positives + w.negatives;
  return rows > 0 ? rate(w.positives / rows) : '-';
}

export function describeSpan(w: OutcomeWindow): string {
  const day = (iso?: string) => (iso ? new Date(iso).toISOString().slice(0, 10) : '');
  if (w.from && w.to) return `${day(w.from)} to ${day(w.to)}`;
  if (w.to) return `before ${day(w.to)}`;
  return w.from ? `from ${day(w.from)}` : w.span ?? '';
}

function decimal(v?: number): string {
  return v === undefined ? '-' : v.toFixed(3);
}

function bounds(low?: number, high?: number, asShare = false): string {
  if (low === undefined || high === undefined) return '-';
  const f = (v: number) => (asShare ? `${(v * 100).toFixed(1)} pts` : v.toFixed(3));
  return `${f(low)} to ${f(high)}`;
}

/** compareRows are the gate numbers of model and rule, the rare-outcome ones or the AUC ones. */
export function compareRows(card: OutcomeCard): [string, string, string, string][] {
  if (card.prAuc === undefined && card.auc === undefined) return [];
  if (card.rare) {
    const budget = percent(card.budget ?? 0.005);
    return [
      ['PR-AUC', decimal(card.prAuc), decimal(card.rulePrAuc), bounds(card.prAucGapLow, card.prAucGapHigh)],
      [`Recall in the top ${budget}`, card.recall === undefined ? '-' : percent(card.recall), card.ruleRecall === undefined ? '-' : percent(card.ruleRecall),
        bounds(card.recallGapLow, card.recallGapHigh, true)],
    ];
  }
  return [['AUC', decimal(card.auc), decimal(card.ruleAuc), bounds(card.aucGapLow, card.aucGapHigh)]];
}

function gateRule(card: OutcomeCard): string {
  const budget = percent(card.budget ?? 0.005);
  return card.rare
    ? `beat the rule on PR-AUC and on recall in the top ${budget} of the test window, with both gaps' lower bounds above 0`
    : 'beat the rule on AUC, with a top-10% gain of at least 10%';
}

const STOPPED = new Set(['refused', 'error']);

export function describeGate(card: OutcomeCard): string {
  if (card.state === 'running') return 'Running now.';
  if (STOPPED.has(card.state) || card.passed === undefined) return card.reason ? sentence(card.reason) : 'The run did not start.';
  if (card.passed) return `Passed: the model ${gateRule(card)}.`;
  return `Did not pass: the model had to ${gateRule(card)}. It failed on: ${(card.failed ?? []).join('; ')}.`;
}

export function describeCalibration(card: OutcomeCard): string | undefined {
  if (card.calibration === undefined) return undefined;
  const brier = card.brierSkill === undefined ? '' : `, Brier skill ${card.brierSkill.toFixed(3)} (lower bound ${decimal(card.brierSkillLow)})`;
  const bar = card.rare ? ` and a bar of ${((card.baseRate ?? 0) / 5).toFixed(5)} (a fifth of it)` : ' and a bar of 0.05';
  return `Calibration error ${card.calibration.toFixed(5)} against a base rate of ${fine(card.baseRate ?? 0)}${bar}${brier}.`;
}

/** describeShift names a moved base rate between the calibration and test windows, which no
 * model fit can repair and which shows up as calibration error. */
export function describeShift(card: OutcomeCard): string | undefined {
  const share = (name: string) => {
    const w = (card.windows ?? []).find((x) => x.window === name);
    const rows = w ? w.positives + w.negatives : 0;
    return rows > 0 ? w!.positives / rows : undefined;
  };
  const cal = share('calibration');
  const test = share('test');
  if (cal === undefined || test === undefined || Math.abs(cal - test) < 0.2 * Math.max(cal, test)) return undefined;
  return `The outcome's share moved from ${fine(cal)} in the calibration window to ${fine(test)} in the test window, so chances set on the calibration window miss the test window.`;
}

export function describeRun(card: OutcomeCard): string | undefined {
  const parts: string[] = [];
  if (card.examples !== undefined) parts.push(`${count(card.examples)} sampled train and calibration rows (${percent(card.sampleShare ?? 1)} of those windows)`);
  if (card.testRows !== undefined) parts.push(`every one of the ${count(card.testRows)} test rows`);
  if (card.features !== undefined) parts.push(`${count(card.features)} features`);
  if (card.seconds !== undefined) parts.push(`${Math.round(card.seconds / 60)} minutes`);
  return parts.length ? `Learned from ${parts.join(', ')}.` : undefined;
}

export function describeCost(card: OutcomeCard): string | undefined {
  const parts: string[] = [];
  if (card.costUsd !== undefined) parts.push(`cost ${money(card.costUsd)}`);
  if (card.estimateUsd !== undefined) parts.push(`reserved ${money(card.estimateUsd)}`);
  if (card.capUsd) parts.push(`cap ${money(card.capUsd)}`);
  return parts.length ? `${parts.join(', ')}.`.replace(/^./, (c) => c.toUpperCase()) : undefined;
}

export function describeScores(card: OutcomeCard): string | undefined {
  const s = card.scores;
  if (!s?.scored) return undefined;
  const drift = s.drift ? ` Drift on this version: ${s.drift}.` : '';
  return `Scored ${count(s.scored)} rows of version ${s.dataVersion ?? '-'}; ${count(s.alerts ?? 0)} carry the alert flag.${drift}`;
}

export function describePredicts(card: OutcomeCard): string {
  const who = card.championApp
    ? `The champion learned on the features of the ${card.championApp} app, which beat CEAP's own features.`
    : card.mode === 'first' ? 'A capped first model CEAP trained by itself.' : 'The gated run after Accept.';
  if (!card.predicts) return who;
  const rows = card.population && !card.predicts.includes(card.population) ? ` (rows where ${card.population})` : '';
  return plainWords(`Predicts: ${card.predicts}${rows}. ${who}`);
}

export function nameAccept(card: OutcomeCard): string {
  return card.passed ? 'Accept and use this model' : 'Accept and learn';
}

const SHOP_ONLY = /^outcome models are left out of the \w+ slices and the \w+ memos in \d+: both read shop columns$/;

function wordLimit(limit: string): string {
  return SHOP_ONLY.test(limit) ? 'the slice checks and the memos do not use this model yet: both read shop columns' : plainWords(limit);
}

/** listEvidence is the leakage, the run, the cost and the limits of a card, as label and value. */
export function listEvidence(card: OutcomeCard): [string, string][] {
  const out: [string, string][] = [
    ['Left out as leakage', plainWords((card.leakage ?? []).join(', ')) || 'none'],
    ['Suspected leakage, left out', (card.suspected ?? []).map((x) => `${plainWords(x.feature)} (AUC ${x.auc.toFixed(3)})`).join(', ') || 'none'],
  ];
  const run = describeRun(card);
  const cost = describeCost(card);
  if (run) out.push(['Run', run]);
  if (cost) out.push(['Cost', cost]);
  return [...out, ...(card.limits ?? []).map((l): [string, string] => ['Limit', wordLimit(l)])];
}
