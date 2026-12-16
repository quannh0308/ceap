import fc from 'fast-check';
import type { components } from '../api/schema';
import { actedHeading, deliverySentence, valueSentence, buildActedSegments, buildEligibleSegments, countNotEligible, describeFunnel, eligibleHeading, goalTitle, resultSentence, subjectNoun, waitingSentence } from './sentences';

type Preview = components['schemas']['Preview'];
type Readout = components['schemas']['Readout'];

function preview(proposed: Record<string, number>, holdout: number): Preview {
  const eligible = Object.values(proposed).reduce((a, b) => a + b, 0) + holdout;
  return {
    datasetRows: 2000, gapsFound: eligible + 10, subjects: 1, eligibleGaps: eligible, eligibleSubjects: 1, notEligible: {}, proposed, holdout,
    notes: {}, budget: [], holdoutEstimate: holdout, cost: { usd: 0, glueDpuSeconds: 0, athenaBytes: 0, paidApiCalls: 0 }, sample: [],
  };
}

const readout = (over: Partial<Readout>): Readout => ({
  programId: 'review-request', window: { from: '2026-12-11', to: '2027-02-28' }, metric: 'answered', status: 'ok',
  arms: { treated: { outcomes: 978, successes: 602, rate: 0.616 }, holdout: { outcomes: 106, successes: 6, rate: 0.057 } },
  uplift: { abs: 0.559, ci95: [0.51, 0.61] }, kinds: [], autofill: null, budget: [], holdoutShare: { target: 0.1, actual: 0.1 },
  replayed: false, replayAuc: null, organicFactor: null, warnings: [], ...over,
});

test('the goal title reads as a sentence', () => {
  expect(goalTitle({ subject: 'order_id', success: 'answered' })).toBe('Every order should get an answer');
  expect(goalTitle({ subject: 'stock_code', success: 'description_present_and_correct' })).toBe('Every stock code should have a correct description');
  expect(goalTitle({})).toBe('Every record should meet its goal');
  expect(subjectNoun('Customer ID')).toBe('customer');
  expect(subjectNoun('id')).toBe('id');
});

test('the eligible segments and the acted segments always add up', () => {
  const counts = fc.record({ ask: fc.nat(5000), auto_fill: fc.nat(5000), none: fc.nat(500) });
  fc.assert(
    fc.property(counts, fc.nat(1000), fc.nat(3000), fc.nat(3000), (proposed, holdout, executed, deferred) => {
      const p = preview(proposed, holdout);
      const total = buildEligibleSegments(p).reduce((n, s) => n + s.count, 0);
      const acted = proposed.ask + proposed.auto_fill;
      const run = { gaps: 0, none: 0, allowed: 0, failed: 0, answered: 0, executed: Math.min(executed, acted), deferred: Math.min(deferred, acted - Math.min(executed, acted)) };
      const actedTotal = buildActedSegments(p, run).reduce((n, s) => n + s.count, 0);
      return total === p.eligibleGaps && actedTotal === acted;
    }),
  );
});

test('the funnel names the remainder of a real run', () => {
  const p = preview({ ask: 178, auto_fill: 1016, none: 0 }, 147);
  expect(buildEligibleSegments(p).map((s) => [s.label, s.count])).toEqual([['CEAP acts', 1194], ['Control group', 147]]);
  const counts = { gaps: 2451, none: 0, allowed: 0, deferred: 158, executed: 1036, failed: 0, answered: 0 };
  expect(buildActedSegments(p, counts).map((s) => s.label)).toEqual(['Done', 'Over today\u2019s budget']);
  expect(countNotEligible(p)).toBe(10);
  expect(describeFunnel(p)).toBe('2,000 rows, 1,351 missing, 1,341 can act, 1,194 acted on');
  expect(eligibleHeading(p)).toBe('All 1,341 records CEAP could act on');
  expect(actedHeading(p)).toBe('Of the 1,194 CEAP acted on');
});

test('the result sentence and the waiting sentence', () => {
  expect(resultSentence(readout({}))).toBe('Asked records got an answer 56 points more often than the control group (51 to 61 points).');
  expect(resultSentence(readout({ metric: 'other', uplift: { abs: -0.02, ci95: [-0.05, 0.01] } }))).toBe(
    'Records CEAP acted on met the goal 2 points less often than the control group (-5 to 1 points). The difference may be chance.',
  );
  expect(resultSentence(readout({ status: 'insufficient_data', uplift: null }))).toBeNull();
  const fraud = { treated: { lossPer1000: 12, payments: 1, loss: 1 }, holdout: { lossPer1000: 30, payments: 1, loss: 1 } } as unknown as Readout['fraud'];
  expect(resultSentence(readout({ fraud }))).toMatch(/Loss per 1,000 payments was 12 with CEAP and 30/);
  expect(waitingSentence(readout({ status: 'insufficient_data' }))).toMatch(/978 acted-on and 106 control-group outcomes are in; the first result shows after 30 of each/);
});

test('the delivery sentence names every receipt status and never counts a missing receipt as sent', () => {
  const text = deliverySentence({ handedOff: 51, sent: 37, skipped: 4, failed: 1, unknown: 7, pending: 2, receiptDays: 3 });
  expect(text).toBe('Handed 51 to your campaign tool: 37 sent, 4 skipped, 1 failed, 7 unknown (no receipt within 3 days), 2 still waiting for a receipt. Only sent ones count as acted on.');
  expect(deliverySentence({ handedOff: 5, sent: 5, skipped: 0, failed: 0, unknown: 0, pending: 0, receiptDays: 3 })).not.toMatch(/unknown|waiting/);
});

test('the value sentence gives both averages, the difference and its interval', () => {
  const v = { treated: { subjects: 400, mean: 12.5 }, holdout: { subjects: 100, mean: 10 }, diff: 2.5, ci95: [0.309, 4.691], windowDays: 30 };
  expect(valueSentence(v)).toBe('Acted-on customers averaged 12.50 against 10.00 for the control group in the 30 days after: 2.50 more (0.31 to 4.69).');
  const small = valueSentence({ ...v, holdout: { subjects: 8, mean: 10 }, ci95: [-1, 6], windowDays: 0 });
  expect(small).toMatch(/control group: 2.50 more \(-1.00 to 6.00\)\. The difference may be chance\. Based on 400 acted-on and 8 control-group customers, a small sample\.$/);
});

test('an uplift on replayed answers says it is simulated', () => {
  expect(resultSentence({ ...readout({}), replayed: true })).toMatch(/^Simulated answers, replayed and not real: Asked records got an answer 56 points more/);
});
