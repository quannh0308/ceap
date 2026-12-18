import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type DataBrain = components['schemas']['DataBrain'];
type LearnedModel = components['schemas']['LearnedModel'];

const RISK_RECIPE = {
  path: 'brain' as const,
  data: [{ dataset: 'olist_orders', version: 1 }, { dataset: 'olist_reviews', version: 1 }],
  features: ['days_to_delivery', 'days_late', 'freight_share', 'price'],
  label: { definition: 'the order\u2019s first review has a score of 2 or less', thresholds: { LOW_SCORE: 2 }, bias: 'trains on orders that got a review; scores open orders, which have none yet' },
  split: { rule: 'time-based split: the oldest 80% of examples by label time train, the newest 20% are the test set', cutoff: '2018-05-02T00:00:00Z', train: { rows: 65605 }, calibration: { rows: 11577 }, test: { rows: 19296 } },
  hyperparameters: { max_depth: 4, eta: 0.1, num_round: 200 },
  seed: 7,
  classWeight: { scalePosWeight: 5.9 },
  rule: { name: 'days from purchase to delivery, undelivered orders first', version: 2 },
  judge: { measure: 'gainAtTop', minGainAtTop: 0.1, minGapLow: 0, maxCalibration: 0.05, draws: 1000 },
  code: { gitSha: 'demo', xgboost: '2.1.3', python: '3.11', numpy: '1.26' },
};
const RISK_TRUST = {
  baseRate: 0.144,
  checks: [{ name: 'negatives', passed: true, detail: '16,500 in the test set; need 10 in each' }],
  calibrationMethod: 'isotonic',
  calibrationBefore: 0.19,
  calibrationAfter: 0.021,
  brierBefore: 0.17,
  brierAfter: 0.11,
  reliability: [{ predicted: 0.05, observed: 0.06, examples: 1930 }, { predicted: 0.42, observed: 0.4, examples: 1930 }],
  intervals: { auc: { low: 0.7, high: 0.72 }, aucGap: { low: 0.07, high: 0.09 }, gainAtTop: { low: 0.71, high: 0.89 } },
};

export interface BrainState {
  polls: Record<string, number>;
  learnedAt: Record<string, string>;
}

export function createBrainState(): BrainState {
  return { polls: {}, learnedAt: {} };
}

const LEARNED_AT = '2026-12-10T06:00:00Z';

const REVIEW_DRIVERS = [
  { feature: 'past_reviews', label: 'Reviews this buyer wrote before', weight: 0.41, direction: 'up' },
  { feature: 'days_since_delivery', label: 'Days since delivery', weight: 0.27, direction: 'down' },
  { feature: 'order_value', label: 'Order value', weight: 0.14, direction: 'up' },
  { feature: 'category', label: 'Product category', weight: 0.1, direction: 'mixed' },
];

const RISK_DRIVERS = [
  { feature: 'days_late', label: 'Days the delivery was late', weight: 0.38, direction: 'up' },
  { feature: 'delivery_days', label: 'Days from purchase to delivery', weight: 0.24, direction: 'up' },
  { feature: 'seller_low_share', label: 'Seller\u2019s past low scores', weight: 0.17, direction: 'up' },
  { feature: 'freight_share', label: 'Shipping cost share of the price', weight: 0.11, direction: 'up' },
];

function buildModels(learnedAt: string): LearnedModel[] {
  return [
    { name: 'review-likely', outcome: 'The buyer writes a review after delivery', entity: 'order', state: 'champion', version: 2, trainedAt: learnedAt, examples: 96478, positives: 61264, auc: 0.74, ruleAuc: 0.61, gainAtTop: 0.6, calibration: 0.018, drivers: REVIEW_DRIVERS, actionIds: ['campaign-reviews', 'campaign-photos'] },
    { name: 'low-score-risk', outcome: 'The order gets a 1 or 2 star review', entity: 'order', state: 'champion', version: 3, trainedAt: learnedAt, examples: 96478, positives: 13875, auc: 0.71, ruleAuc: 0.63, gainAtTop: 0.8, calibration: 0.021, drivers: RISK_DRIVERS, actionIds: ['check-review-before-delivery'], recipe: RISK_RECIPE, trust: RISK_TRUST,
      action: { model: 'low-score-risk', text: 'No action uses these scores: this data has no person key, so no action can reach one scored row.', budget: '482 alerts: the top 0.5% of 96,478 scored rows, the alert budget of the scoring run. No action reads them.' } },
    { name: 'repeat-buyer', outcome: 'The customer buys again within 6 months', entity: 'customer', state: 'rejected', reason: 'It did not meet the promotion bar against the simple rule (days since the last order), so CEAP keeps the rule.', version: 1, trainedAt: learnedAt, examples: 96096, positives: 2997, auc: 0.58, ruleAuc: 0.57, gainAtTop: 0.03, calibration: 0.009 },
    { name: 'answers-ask', outcome: 'The customer answers a CEAP ask', entity: 'customer', state: 'no_labels', reason: 'CEAP has not sent an ask yet, so there are no answers to learn from.', examples: 0, positives: 0 },
  ];
}

function buildLoop(learnedAt: string, learning: boolean): DataBrain['loop'] {
  return [
    { step: 'notice', label: 'Notice', state: 'done', at: '2026-12-10T08:30:00Z', note: '6 things to act on' },
    { step: 'predict', label: 'Predict', state: 'done', at: '2026-12-10T08:35:00Z', note: '99,441 orders scored' },
    { step: 'decide', label: 'Decide', state: 'done', at: '2026-12-10T08:36:00Z', note: '6 actions ranked' },
    { step: 'act', label: 'Act', state: 'waiting', note: 'No campaign started yet' },
    learning ? { step: 'learn', label: 'Learn', state: 'running', at: learnedAt, note: 'Learning from the latest outcomes' } : { step: 'learn', label: 'Learn', state: 'done', at: learnedAt, note: '2 models in use' },
  ];
}

function markTraining(models: LearnedModel[]): LearnedModel[] {
  return models.map((m) => (m.state === 'no_labels' ? m : { ...m, state: 'training', reason: undefined }));
}

export function buildDemoBrain(state: BrainState, id: string): DataBrain {
  if (id !== 'olist_orders') return { id, state: 'unavailable', reason: 'This data has no outcome CEAP can learn from yet, such as a review or a repeat order.', models: [], loop: [] };
  const learnedAt = state.learnedAt[id] ?? LEARNED_AT;
  const learning = (state.polls[id] ?? 0) > 0;
  const models = buildModels(learnedAt);
  return { id, state: learning ? 'learning' : 'ready', models: learning ? markTraining(models) : models, loop: buildLoop(learnedAt, learning) };
}

function pollDemoBrain(state: BrainState, id: string): DataBrain {
  const left = state.polls[id] ?? 0;
  if (left > 0) state.polls[id] = left - 1;
  if (left === 1) state.learnedAt[id] = new Date().toISOString();
  return buildDemoBrain(state, id);
}

export function buildBrainHandlers(base: string, state: BrainState, known: (id: string) => boolean): HttpHandler[] {
  const missing = () => HttpResponse.json({ code: 'not_found', message: 'dataset not found', details: [] }, { status: 404 });
  return [
    http.get(`${base}/datasets/:id/brain`, ({ params }) => (known(String(params.id)) ? HttpResponse.json(pollDemoBrain(state, String(params.id))) : missing())),
    http.post(`${base}/datasets/:id/brain/learn`, ({ params }) => {
      const id = String(params.id);
      if (!known(id)) return missing();
      if ((state.polls[id] ?? 0) > 0) return HttpResponse.json({ code: 'conflict', message: 'CEAP is already learning', details: [] }, { status: 409 });
      state.polls[id] = 2;
      return HttpResponse.json(buildDemoBrain(state, id));
    }),
  ];
}
