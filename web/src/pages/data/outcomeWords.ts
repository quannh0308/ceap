import type { components } from '../../api/schema';
import { count, money, percent } from '../../lib/format';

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

export function describeShare(w: OutcomeWindow): string {
  const rows = w.positives + w.negatives;
  return rows > 0 ? rate(w.positives / rows) : '-';
}

export function describeSpan(w: OutcomeWindow): string {
  const day = (iso?: string) => (iso ? new Date(iso).toISOString().slice(0, 10) : '');
  if (w.from && w.to) return `${day(w.from)} to ${day(w.to)}`;
  if (w.to) return `before ${day(w.to)}`;
  return w.from ? `from ${day(w.from)}` : '';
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

export function describeGate(card: OutcomeCard): string {
  if (card.state === 'running') return 'Running now.';
  if (card.state === 'refused' || card.state === 'error') return card.reason ?? 'The run did not start.';
  if (card.passed === undefined) return card.reason ?? '';
  const rule = card.rare
    ? `beat the rule on PR-AUC and on recall in the top ${percent(card.budget ?? 0.005)} of the test window, with both gaps' lower bounds above 0`
    : 'beat the rule on AUC, with a top-10% gain of at least 10%';
  if (card.passed) return `Passed: the model ${rule}.`;
  return `Did not pass: the model had to ${rule}. ${(card.failed ?? []).join('; ')}.`;
}

export function describeCalibration(card: OutcomeCard): string | undefined {
  if (card.calibration === undefined) return undefined;
  const brier = card.brierSkill === undefined ? '' : `, Brier skill ${card.brierSkill.toFixed(3)} (lower bound ${decimal(card.brierSkillLow)})`;
  return `Calibration error ${card.calibration.toFixed(4)} against a base rate of ${rate(card.baseRate ?? 0)}${brier}.`;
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
