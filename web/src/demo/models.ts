import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Model = components['schemas']['Model'];
type ModelVersion = components['schemas']['ModelVersion'];

function buildVersion(version: number, status: ModelVersion['status'], lift: number, trainedAt: string): ModelVersion {
  return { version, status, trainedAt, metrics: { k: 20, valueAtBudget: 14, championValue: 12, lift, precisionAtK: 0.7, auc: 0.74 } };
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
