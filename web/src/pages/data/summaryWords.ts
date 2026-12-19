import type { components } from '../../api/schema';

type BusinessAction = components['schemas']['BusinessAction'];
type AskedQuestion = components['schemas']['AskedQuestion'];
type StandOut = components['schemas']['StandOut'];

export const MAX_FINDINGS = 3;

/** describeMeasure says how CEAP measures a business action: its test's power, else its next rung. */
export function describeMeasure(a: BusinessAction): string {
  const power = a.guidance?.power;
  if (power?.passed) {
    return `A holdout test on ${power.pairs} matched zone pairs; it can see a ${power.mdePct.toFixed(1)}% change in ${power.duration} weeks.`;
  }
  const next = a.next.charAt(0).toUpperCase() + a.next.slice(1);
  return next.endsWith('.') ? next : `${next}.`;
}

/** describeEffect is the action's expected effect, or that a test must find it. */
export function describeEffect(a: BusinessAction): string {
  if (!a.strength) return 'Unknown until the test reads it.';
  const short = a.effect.split('. ')[0];
  return short.endsWith('.') ? short : `${short}.`;
}

export interface Finding {
  key: string;
  title?: string;
  text: string;
}

/**
 * pickFindings are what stands out: the top answered questions CEAP asked of this data. A value count, such as the
 * share of one value in a column, is a profile fact and stays out; with no answered question the other facts show.
 */
export function pickFindings(asked: AskedQuestion[] | undefined, facts: StandOut[] | undefined): Finding[] {
  const answered = (asked ?? []).filter((q) => q.readiness === 'ready' && q.answer).sort((a, b) => a.rank - b.rank);
  if (answered.length > 0) return answered.slice(0, MAX_FINDINGS).map((q) => ({ key: q.id, title: q.text, text: firstSentences(q.answer, 2) }));
  return (facts ?? []).filter((f) => f.kind !== 'concentration').slice(0, MAX_FINDINGS).map((f) => ({ key: `${f.dataset}-${f.finding}`, text: f.finding }));
}

/** firstSentence is the text up to its first full stop followed by a space, or up to a colon that opens a list. */
export function firstSentence(text: string): string {
  const stop = text.indexOf('. ');
  const colon = text.indexOf(': ');
  if (colon > 0 && (stop < 0 || colon < stop)) return `${text.slice(0, colon)}.`;
  return stop > 0 ? text.slice(0, stop + 1) : text;
}

/** firstSentences keeps the first n sentences of a text. */
export function firstSentences(text: string, n: number): string {
  const parts = text.split(/(?<=\.) (?=[A-Z])/);
  return parts.slice(0, n).join(' ');
}
