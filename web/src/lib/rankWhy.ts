/** rankLine is the one sentence every ranked list uses to say why an item ranks where it does: "Ranked N:" and the
 * reasons in words, joined with "and". The score maths behind a rank shows only in Engineer view. */
export function rankLine(rank: number, reasons: Array<string | undefined | false>): string {
  const kept = reasons.filter((r): r is string => typeof r === 'string' && r.trim() !== '').map((r) => r.trim().replace(/\.$/, ''));
  return kept.length ? `Ranked ${rank}: ${kept.join(', and ')}.` : `Ranked ${rank}.`;
}

/** RANK_MATHS finds the score maths a customer view must never show: a score, a rung, a weight or actionability. */
export const RANK_MATHS = /\bscore \d|\brung\b|\bactionability\b|\bscaled \d|\bconfidence \d/i;
