import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type FreeAskAnswer = components['schemas']['FreeAskAnswer'];

const PLAN = { table: 'ds_demo__cube', grain: 'month', measures: [{ name: 'rows', measure: 'rows' }], groups: ['year'], limit: 10 };

/** buildDemoAnswer is a free ask answer as the API returns it; every number phrase in its text was written by code. */
export function buildDemoAnswer(id: string, askId: string, reused = false): FreeAskAnswer {
  return {
    state: 'answered', askId, readAs: `the count of rows in ${id} data, where year is 2015 or 2016, by year`,
    text: 'The data had 4,120 fewer rows (-6.1%) in 2016 than in 2015.',
    numbers: { rows_2015: 67500, rows_2016: 63380, diff_rows: -4120, pct_rows: -6.1 },
    strength: 'observed', version: 3, dataDate: '2016-12-31', costUsd: 0.0042, hiddenGroups: 2,
    sql: `SELECT substr(c.month, 1, 4) AS "year", sum(c."rows") AS "rows" FROM "ds_${id}__cube" c WHERE c._dataset_version = 3 AND c.grain = 'month' GROUP BY 1 HAVING sum(c."rows") >= 20 ORDER BY 1 LIMIT 10`,
    plan: PLAN, read: [id], limits: ['2 small groups hidden.'], askedAt: '2026-12-18T10:00:00Z',
    reusedFrom: reused ? { askId: 'first', askedAt: '2026-12-17T09:00:00Z' } : undefined,
  };
}

function replyTo(id: string, body: { text?: string; plan?: unknown; reading?: number }): FreeAskAnswer {
  const text = (body.text ?? '').toLowerCase();
  if (body.plan) return buildDemoAnswer(id, 'again', true);
  if (body.reading !== undefined) return buildDemoAnswer(id, 'picked');
  if (text.includes('busiest')) {
    return { state: 'clarify', askId: 'clarify1', costUsd: 0.001, hiddenGroups: 0, text: 'This question could mean more than one thing. Pick one reading.',
      readings: [{ readAs: 'the count of rows by hour of day', plan: PLAN }, { readAs: 'the count of rows by day', plan: PLAN }] };
  }
  if (text.includes('rider')) return { state: 'cannot_answer', askId: 'no', costUsd: 0.001, hiddenGroups: 0, text: 'No rider id: CEAP cannot follow a rider.' };
  if (text.includes('slow')) return { state: 'running', askId: 'slow1', costUsd: 0, hiddenGroups: 0, readAs: 'the minimum fare in demo data' };
  return buildDemoAnswer(id, 'ask1');
}

export function buildAskHandlers(base: string): HttpHandler[] {
  return [
    http.post(`${base}/families/:id/asks`, async ({ params, request }) => HttpResponse.json(replyTo(String(params.id), (await request.json()) as { text?: string }))),
    http.get(`${base}/families/:id/asks/:askId`, ({ params }) => HttpResponse.json(buildDemoAnswer(String(params.id), String(params.askId)))),
  ];
}
