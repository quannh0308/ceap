import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Model = components['schemas']['Model'];
type ModelVersion = components['schemas']['ModelVersion'];
type CandidateBoard = components['schemas']['CandidateBoard'];

export function buildDemoCandidates(program: string): CandidateBoard {
  const evalSet = `${program}/2026-12-13/description`;
  const card = (value: number, ci95: number[], rows: number, costPerAction: number) => ({ metric: 'exact_match', value, ci95, rows, failed: 0, coverage: 1, costPerAction });
  if (program === 'review-request') return { program, candidates: [], champions: {}, sets: [], drift: buildDemoDrift() };
  if (program !== 'catalog-fill') return { program, candidates: [], champions: {}, sets: [] };
  return {
    program,
    champions: { fill_method: 'auto_fill:lookup_same_key' },
    sets: [{ id: evalSet, rows: 100, truth: 'masked values', frozenAt: '2026-12-13T10:00:00Z' }],
    candidates: [
      { program, kind: 'fill_method', id: 'auto_fill:lookup_same_key', status: 'champion', reason: 'first fill method of the program, so it is the champion', evalSet, scoredAt: '2026-12-13T10:00:00Z', scorecard: card(0.85, [0.78, 0.92], 100, 0) },
      { program, kind: 'fill_method', id: 'enrich:app:rag-enrich/grounded', status: 'offline_failed', reason: "costs $0.00003 per action and filled nothing right", evalSet, scoredAt: '2026-12-13T10:00:00Z', scorecard: card(0, [0, 0], 20, 0.00003) },
    ],
  };
}

export function buildDemoDrift(): NonNullable<CandidateBoard['drift']> {
  return {
    week: '2026-12-14',
    limit: 0.2,
    features: [
      { feature: 'freight_value', psi: 0.31, drifted: true },
      { feature: 'delivery_days', psi: 0.12, drifted: false },
      { feature: 'price', psi: 0.04, drifted: false },
    ],
  };
}

function buildVersion(version: number, status: ModelVersion['status'], gainAtBudget: number, trainedAt: string): ModelVersion {
  return { version, status, trainedAt, metrics: { k: 20, valueAtBudget: 14, championValue: 12, gainAtBudget, precisionAtK: 0.7, auc: 0.74 } };
}

export function buildDemoModels(): Record<string, Model> {
  const champion = buildVersion(1, 'champion', 0.12, '2026-12-01T03:00:00Z');
  return {
    'response-propensity': {
      name: 'response-propensity',
      program: 'review-request',
      champion,
      versions: [buildVersion(2, 'candidate', 0.01, '2026-12-08T03:00:00Z'), champion],
    },
  };
}

export function buildModelHandlers(base: string, models: Record<string, Model> = buildDemoModels()): HttpHandler[] {
  let started = 0;
  const notFound = () => HttpResponse.json({ code: 'model_not_found', message: 'model not found', details: [] }, { status: 404 });
  return [
    http.get(`${base}/programs/:id/candidates`, ({ params }) => HttpResponse.json(buildDemoCandidates(String(params.id)))),
    http.get(`${base}/models/:name`, ({ params }) => {
      const model = models[String(params.name)];
      return model ? HttpResponse.json(model) : notFound();
    }),
    http.post(`${base}/models/:name/train`, ({ params }) => {
      if (!models[String(params.name)]) return notFound();
      started += 1;
      return HttpResponse.json({ executionId: `train-demo-${started}` }, { status: 202 });
    }),
  ];
}
