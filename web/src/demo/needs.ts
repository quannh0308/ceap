import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type DataNeed = components['schemas']['DataNeed'];

export type NeedState = Record<string, DataNeed[]>;

const ROWS = 1_067_371;

function requestText(n: DataNeed): string {
  const s = n.suggested;
  return `Data request for online_retail_full: ${n.what}.\nWhy it matters: ${n.why}\nReach: ${n.reach.rows.toLocaleString('en-US')} rows.\nIt unlocks: ${n.unlocks.join(', ')}.\nSuggested column: ${s?.column} (${s?.type}).\nDataset page: /datasets/online_retail_full\n`;
}

function withText(n: DataNeed): DataNeed {
  return { ...n, requestText: requestText(n) };
}

export function createNeedState(): NeedState {
  return {
    online_retail_full: [
      { needId: 'measured:customer_id', source: 'measured', what: 'customer_id is empty on 243,007 rows (22.8%)', why: 'Without it the order cannot be followed up and no customer can be asked about it.', unlocks: ['review-request'], reach: { rows: 243_007 }, effect: { measured: true, rows: 243_007, text: '243,007 rows that no program can act on until customer_id is filled.' }, suggested: { column: 'customer_id', type: 'string', personal: false }, status: 'open' },
      { needId: 'template:contact', source: 'template', what: 'No customer email or phone number', why: 'CEAP cannot ask any customer anything without a way to reach them.', unlocks: ['review-request', 'ask'], reach: { rows: ROWS }, effect: { measured: false, text: 'Not measured: no row has it, so nothing it unlocks can start.' }, suggested: { column: 'customer_email', type: 'string', personal: true }, status: 'open' },
      { needId: 'proposed:productcategory', source: 'proposed', what: 'product category', why: 'Catalog checks and best customers by category need a category on each product.', unlocks: [], reach: { rows: ROWS }, effect: { measured: false, text: 'Not measured: proposed by the language model.' }, suggested: { column: 'product_category', type: 'string', personal: false }, status: 'proposed' },
    ].map((n) => withText(n as DataNeed)),
  };
}

export function buildNeedHandlers(base: string, state: NeedState): HttpHandler[] {
  const find = (id: string, needId: string) => (state[id] ?? []).find((n) => n.needId === needId);
  return [
    http.get(`${base}/datasets/:id/needs`, ({ params }) => HttpResponse.json({ id: params.id, version: 1, needs: state[params.id as string] ?? [] })),
    http.put(`${base}/datasets/:id/needs/:needId`, async ({ params, request }) => {
      const n = find(params.id as string, params.needId as string);
      const body = (await request.json()) as { action: string };
      if (!n || n.source !== 'proposed') return HttpResponse.json({ code: 'invalid_request', message: 'only a proposed need can be reviewed', details: [] }, { status: 400 });
      n.status = body.action === 'accept' ? 'open' : 'rejected';
      return HttpResponse.json(n);
    }),
    http.post(`${base}/datasets/:id/needs/:needId/request`, ({ params }) => {
      const n = find(params.id as string, params.needId as string);
      if (!n) return HttpResponse.json({ code: 'not_found', message: 'need not found', details: [] }, { status: 404 });
      n.request = { channel: 'copy', status: 'open', sentAt: new Date().toISOString(), updatedBy: 'demo' };
      return HttpResponse.json(n);
    }),
  ];
}
