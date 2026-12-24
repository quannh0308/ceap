import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';
import { DEMO_MODELS } from './memos';

type ModelView = components['schemas']['ModelView'];

const CURVE = [0.01, 0.02, 0.05, 0.1, 0.15, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1].map((share) => ({
  share, recall: Math.min(1, share * 2.2 - share * share * 1.2), fpr: share * 0.8, precision: 0.6 - share * 0.2,
  ruleRecall: Math.min(1, share * 1.6 - share * share * 0.6), ruleFpr: share * 0.9, rulePrecision: 0.45 - share * 0.05,
}));

/** DEMO_MODEL_VIEW is an invented classifier page: every number is made up for the demo and the tests. */
export const DEMO_MODEL_VIEW: ModelView = {
  ref: 'review-writer@olist_orders', title: 'Review writer', kind: 'classifier', family: 'olist_orders', version: 2,
  predicts: 'The buyer writes a review with text', forWhom: 'orders', decision: 'Not in use yet: Review campaign for products with none would use it and has not started.',
  usedBy: [{ title: 'Review campaign for products with none', link: '/data/olist_orders/actions', kind: 'action', state: 'blocked' }],
  verdict: { state: 'beats', text: 'It ranks 58 of 100 pairs the right way round; the simple rule (the buyer\'s earlier written reviews) ranks 51. It beats the baseline and passed its check.',
    measure: 'pairs ranked the right way round, of 100', model: 0.576, baseline: 0.51, baselineName: 'the simple rule (the buyer\'s earlier written reviews)', low: 0.058, high: 0.074, higherIsBetter: true },
  chart: { kind: 'gains', curve: CURVE, measure: 'pairs ranked the right way round, of 100', source: 'the test rows of this version, as its training run recorded them' },
  drivers: [{ feature: 'days_to_delivery', label: 'Days from purchase to delivery', weight: 0.23, direction: 'up' }, { feature: 'days_late', label: 'Days late against the promised date', weight: 0.14, direction: 'down' }],
  examples: { unit: 'orders', note: 'Test orders grouped by the chance the model gave them: how many there are, the chance it gave and how many had the outcome. CEAP shows counts only, never who.',
    top: [{ label: 'Highest score group 1 of 10', rows: 1973, chance: 0.62, observed: 0.6 }], bottom: [{ label: 'Lowest score group 1 of 10', rows: 1973, chance: 0.29, observed: 0.3 }] },
  versions: [
    { version: 2, trainedAt: '2026-12-21T03:03:07Z', state: 'promoted', live: true, reason: 'Promoted: it passed its check against the rule.', model: 0.576, baseline: 0.51 },
    { version: 1, trainedAt: '2026-12-14T03:01:00Z', state: 'refused', live: false, reason: 'Refused: top-10% gain < 10%.', model: 0.55, baseline: 0.51 },
  ],
  health: { state: 'not_monitored', reason: 'Not monitored yet: the first check runs on the next data version.', link: '/models/review-writer@olist_orders/health', lastTrain: { at: '2026-12-21T03:03:07Z', state: 'champion' } },
  lineage: { tables: [{ dataset: 'olist_orders', version: 2 }], split: 'time-based split: the oldest 80% train, the newest 20% test', code: 'CEAP code c499a200, xgboost 2.1.3' },
  checks: [], absent: [],
};

/** viewOfRow is the page of a demo model with no fixture of its own: only what its Models row says, every other block
 * named as not recorded, as the API does for a model with no records. */
function viewOfRow(ref: string): ModelView | undefined {
  const row = DEMO_MODELS.find((m) => m.ref === ref);
  if (!row) return undefined;
  const absent = ['verdict', 'chart', 'drivers', 'examples', 'versions', 'lineage'].map((block) => ({ block, reason: 'The demo holds no record of it for this model.' }));
  return { ref, title: row.name, family: row.family, version: row.version, predicts: row.outcome, health: { state: row.health.state, reason: row.health.reason, link: row.health.link ?? undefined },
    usedBy: (row.drives ?? []).map((d) => ({ title: d.title, kind: 'action' as const, state: d.state })), checks: [], absent };
}

export function buildModelViewHandlers(base: string): HttpHandler[] {
  return [
    http.get(`${base}/models/:name/view`, ({ params }) => {
      const ref = String(params.name);
      const view = ref === DEMO_MODEL_VIEW.ref ? DEMO_MODEL_VIEW : viewOfRow(ref);
      return view ? HttpResponse.json(view) : HttpResponse.json({ code: 'not_found', message: 'no such model on your Models list', details: [] }, { status: 404 });
    }),
  ];
}
