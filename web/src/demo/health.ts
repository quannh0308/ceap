import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type ModelHealth = components['schemas']['ModelHealth'];
type ModelGaps = components['schemas']['ModelGaps'];
type ModelRemedy = components['schemas']['ModelRemedy'];

const PIN = 'c'.repeat(64);
const BINS = ['up to 3', '3 to 6', '6 to 9', '9 to 12', '12 to 16', 'over 16'];

function feature(name: string, label: string, psi: number, nullPsi: number, state: string, ks?: number): components['schemas']['HealthFeature'] {
  return {
    feature: name, label, kind: ks === undefined ? 'count' : 'continuous', psi, nullPsi, ks, nullKs: ks === undefined ? undefined : 0.031,
    missingRef: 0.42, missingNow: 0.43, state, bins: BINS, refShares: [0.2, 0.3, 0.2, 0.15, 0.1, 0.05], nowShares: [0.15, 0.2, 0.2, 0.2, 0.15, 0.1], pin: PIN,
  };
}

export const DEMO_HEALTH: ModelHealth = {
  ref: 'low-score-risk@olist_orders', name: 'low-score-risk', family: 'olist_orders', state: 'watch',
  reason: 'flagged on this data version only: drift:days_to_delivery',
  verdict: 'Watch on data version 7 (planted: +5 days on days_to_delivery for orders in RJ): flagged on this data version only: drift:days_to_delivery.',
  dataVersion: 7, replay: 'planted: +5 days on days_to_delivery for orders in RJ', modelVersion: 6, decider: 'rule', referenceDataVersion: 6, referenceReplay: 'replayed: orders to 2018-08-31',
  records: { label: 'records checked', value: 6512, unit: 'records', pin: PIN }, tooFew: false,
  steps: [
    { loop: 2, number: 1, name: 'Monitor', does: 'data drift and label delay per model', state: 'attention', text: 'Watch on data version 7: one feature moved beyond noise.', next: 'Check the drifted features below against what changed in the data.', counts: [] },
    { loop: 2, number: 2, name: 'Shadow inference', does: 'score new data with the champion and a challenger', state: 'done', text: 'Version 5 scored 6,512 records of data version 7 next to what decides now. No action reads these scores.', counts: [] },
    { loop: 2, number: 3, name: 'Gap analysis', does: 'where the error comes from, by slice and feature', state: 'attention', text: 'The error comes most from buyer region = RJ, on 2,140 test set of data version 7: excess log loss 0.041 (0.012 to 0.073).', link: '/models/low-score-risk@olist_orders/gaps', counts: [] },
    { loop: 2, number: 4, name: 'Remedy ladder', does: 'the cheapest repair whose trigger holds', state: 'done', text: 'No repair yet: no rung\'s trigger holds on data version 7. CEAP checks again on the next data version.', link: '/models/low-score-risk@olist_orders/remedy', counts: [] },
    { loop: 2, number: 5, name: 'Gate', does: 'a model must pass the bar before an action uses it', state: 'done', text: 'No version passed the bar, so the rule decides.', counts: [] },
  ],
  features: [
    feature('days_to_delivery', 'Days from purchase to delivery', 0.264, 0.012, 'drifted', 0.18),
    feature('price', 'Order price', 0.004, 0.009, 'stable', 0.02),
    feature('past_orders', "Buyer's earlier orders", 0.001, 0.002, 'stable'),
  ],
  prediction: feature('chance', "The model's chances", 0.031, 0.01, 'stable', 0.05),
  skew: [{ feature: 'days_to_delivery', label: 'Days from purchase to delivery', psi: 3.1, missingTrain: 0, missingScoring: 0.42, skewed: true }],
  labels: { newestLabel: '2018-10-17T00:00:00Z', waiting: 2210, late: false, pin: PIN },
  concept: { state: 'not_measured', text: 'Not measured yet: 140 new labels, 21 positive; need 200 and 20.' },
  challenger: 5, challengerRole: 'the newest other version that passed the label checks',
  next: 'No repair yet: no rung\'s trigger holds on data version 7. CEAP checks again on the next data version.',
  gateText: 'The bar is the top-10% gain over the rule: a model must find at least 10% more positives than the rule among the top 10% of records, with calibration error at most 0.05.',
  shadowTable: 'shadow_olist_orders_low_score_risk',
  points: [{ dataVersion: 6, challengerVersion: 5, records: 1203, positives: 171, championAuc: 0.612, championLow: 0.571, championHigh: 0.655, challengerAuc: 0.634, challengerLow: 0.592, challengerHigh: 0.676, pin: PIN, challengerGain: 0.028 }],
  series: [
    { dataVersion: 6, state: 'healthy', reason: 'no feature moved beyond noise', replay: 'replayed: orders to 2018-08-31', drifted: 0 },
    { dataVersion: 7, state: 'watch', reason: 'flagged on this data version only: drift:days_to_delivery', replay: 'planted', drifted: 1, note: 'The planted shift reached PSI 0.264 on days from purchase to delivery (noise gives up to 0.012), so the monitor flagged it.' },
  ],
};

export const DEMO_GAPS: ModelGaps = {
  ref: DEMO_HEALTH.ref, name: 'low-score-risk', state: 'found', dataVersion: 7, replay: DEMO_HEALTH.replay, modelVersion: 6, source: 'test set',
  verdict: 'The error comes most from buyer region = RJ, on 2,140 test set of data version 7: excess log loss 0.041 (0.012 to 0.073).',
  note: 'Error shares add up to 1 only within one feature\'s slices, its "other" slice included.', examples: 2140, positives: 290, checked: 61, tooSmall: 23, draws: 2000,
  slices: [{ feature: 'region', label: 'Buyer region', value: 'RJ', examples: 330, positives: 61, auc: 0.58, calibrationGap: 0.071, excess: 0.041, low: 0.012, high: 0.073, errorShare: 0.19, rowShare: 0.154, pin: PIN }],
  features: [{ feature: 'days_to_delivery', label: 'Days from purchase to delivery', psi: 0.264, nullPsi: 0.012, importance: 0.54, impact: 1, pin: PIN }],
};

function rung(n: number, name: string, applies: boolean, gate: string, gateText: string, capUsd: number): components['schemas']['RemedyRung'] {
  return { rung: n, name, applies, trigger: false, triggerText: 'not measured', gate, gateText, who: n >= 4 ? 'a person' : 'a person accepts the proposal', capUsd, usedUsd: 0 };
}

export const DEMO_REMEDY: ModelRemedy = {
  ref: DEMO_HEALTH.ref, name: 'low-score-risk', path: 'brain', decider: 'rule', mode: 'propose', dataVersion: 7,
  verdict: 'No rung\'s trigger holds: no trigger holds.', next: DEMO_HEALTH.next ?? '', canRollBack: false, rollBack: 'Nothing to roll back: no earlier champion is kept.',
  judged: 'No change to judge yet.',
  rungs: [
    rung(0, 'The rule decides', false, 'not_run', 'The rule decides already.', 0),
    rung(1, 'Recalibrate', false, 'not_run', 'Not while the rule decides: the rule\'s band rates are what it serves.', 0.1),
    rung(2, 'Retune the threshold', true, 'not_run', 'Measured on new labels only; there are not enough yet.', 0.05),
    { ...rung(3, 'Retrain on a recent window with replay', true, 'not_run', 'Runs with the weekly relearn, each Monday at 03:00 UTC.', 2), costUsd: 0.06 },
    rung(4, 'Fix features', true, 'person', 'A person reviews and accepts; it changes no model on its own.', 0),
    rung(5, 'New model', true, 'person', 'A person reviews and accepts; it changes no model on its own.', 0),
  ],
  history: [],
};

export function buildHealthHandlers(base: string): HttpHandler[] {
  const empty = (name: string): ModelHealth => ({ ref: name, name: name.split('@')[0], state: 'not_monitored', reason: 'Not monitored yet: the first check runs on the next data version.',
    verdict: 'Not monitored yet: the first check runs on the next data version.', steps: [], features: [], skew: [], points: [], series: [] });
  return [
    http.get(`${base}/models/:name/health`, ({ params }) => HttpResponse.json(params.name === DEMO_HEALTH.ref ? DEMO_HEALTH : empty(String(params.name)))),
    http.get(`${base}/models/:name/gaps`, ({ params }) => HttpResponse.json(params.name === DEMO_HEALTH.ref ? DEMO_GAPS : { ...DEMO_GAPS, ref: String(params.name), state: 'not_run', slices: [], features: [], verdict: 'Slice error analysis has not run yet.' })),
    http.get(`${base}/models/:name/remedy`, () => HttpResponse.json(DEMO_REMEDY)),
    http.put(`${base}/models/:name/remedy`, async ({ request }) => HttpResponse.json({ ...DEMO_REMEDY, mode: ((await request.json()) as { mode: string }).mode })),
    http.get(`${base}/models/:name/drift`, ({ params }) =>
      params.name === DEMO_HEALTH.ref ? HttpResponse.json({ ref: DEMO_HEALTH.ref, dataVersion: 7, features: DEMO_HEALTH.features }) : HttpResponse.json({ message: 'not found' }, { status: 404 })),
  ];
}
