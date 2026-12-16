import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type ModelHealth = components['schemas']['ModelHealth'];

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
    { loop: 2, number: 3, name: 'Gap analysis', does: 'where the error comes from, by slice and feature', state: 'not_run', text: 'No slice error analysis has run yet.', counts: [] },
    { loop: 2, number: 4, name: 'Remedy ladder', does: 'the cheapest repair whose trigger holds', state: 'not_run', text: 'No remedy rung is picked from a trigger yet.', counts: [] },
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
  challenger: 5, shadowTable: 'shadow_olist_orders_low_score_risk',
  points: [{ dataVersion: 6, challengerVersion: 5, records: 1203, positives: 171, championAuc: 0.612, championLow: 0.571, championHigh: 0.655, challengerAuc: 0.634, challengerLow: 0.592, challengerHigh: 0.676, pin: PIN }],
  series: [
    { dataVersion: 6, state: 'healthy', reason: 'no feature moved beyond noise', replay: 'replayed: orders to 2018-08-31', drifted: 0 },
    { dataVersion: 7, state: 'watch', reason: 'flagged on this data version only: drift:days_to_delivery', replay: 'planted', drifted: 1 },
  ],
};

export function buildHealthHandlers(base: string): HttpHandler[] {
  const empty = (name: string): ModelHealth => ({ ref: name, name: name.split('@')[0], state: 'not_monitored', reason: 'Not monitored yet: the first check runs on the next data version.',
    verdict: 'Not monitored yet: the first check runs on the next data version.', steps: [], features: [], skew: [], points: [], series: [] });
  return [
    http.get(`${base}/models/:name/health`, ({ params }) => HttpResponse.json(params.name === DEMO_HEALTH.ref ? DEMO_HEALTH : empty(String(params.name)))),
    http.get(`${base}/models/:name/drift`, ({ params }) =>
      params.name === DEMO_HEALTH.ref ? HttpResponse.json({ ref: DEMO_HEALTH.ref, dataVersion: 7, features: DEMO_HEALTH.features }) : HttpResponse.json({ message: 'not found' }, { status: 404 })),
  ];
}
