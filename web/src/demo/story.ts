import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type FamilyStory = components['schemas']['FamilyStory'];

const SQL = 'SELECT month, sum(rows) AS "rows" FROM "ds_olist_orders__cube" WHERE _dataset_version = 1 AND grain = \'day\' GROUP BY month ORDER BY month';

/** buildDemoStory is a transaction story for the demo's order table, with one clean rule and one field start. */
export function buildDemoStory(id: string, built: boolean): FamilyStory {
  const base: FamilyStory = {
    id, dataset: id, version: 1, shape: 'transaction', status: built ? 'built' : 'failed',
    shapeLine: 'Transactions: one row per order, with time (order_purchase_timestamp) and amount (payment_value).',
    statements: [], rules: [], starts: [],
  };
  if (!built) return { ...base, reason: 'counts do not match: the cube holds 99,440 rows, the version 99,441' };
  return {
    ...base, rows: 99441, cleanRows: 99430, builtAt: '2026-12-18T12:00:00Z',
    statements: [
      { id: 'volume', text: 'Transactions by month go from 4 in month 2016-09 to 7,544 in month 2018-08; the busiest is month 2017-11 with 7,544.', value: 7544, unit: 'count', denominator: 'transactions in month 2017-11', sql: SQL, cells: "_dataset_version = 1 AND grain = 'day'",
        chart: { kind: 'line', points: [{ label: '2016-09', value: 4 }, { label: '2017-11', value: 7544 }, { label: '2018-08', value: 6512 }] } },
      { id: 'amount', text: 'The median payment value is 100.00 and the 99th percentile 1,030.00; the average is 154.10.', value: 100, unit: 'count', denominator: 'clean transactions', sql: SQL, cells: "_dataset_version = 1 AND grain = 'type'" },
    ],
    rules: [{ name: 'negative payment value', kind: 'error', sql: 'CAST("payment_value" AS double) < 0', count: 11, share: 0.0001, months: ['2017-03'], examples: [{ payment_value: '-4.00', order_status: 'canceled' }] }],
    starts: [{ dataset: id, column: 'order_delivered_customer_date', kind: 'not_set_while', text: 'Not set while order status is canceled: all 2,965 empty rows have order status canceled.', value: 'order_status=canceled', rows: 2965 }],
  };
}

export function buildStoryHandlers(base: string, rowsOf: (id: string) => number | undefined): HttpHandler[] {
  const built = new Set<string>();
  return [
    http.get(`${base}/datasets/:id/story`, ({ params }) => {
      const id = String(params.id);
      if (rowsOf(id) === undefined) return HttpResponse.json({ code: 'not_found', message: 'dataset not found', details: [] }, { status: 404 });
      return HttpResponse.json(buildDemoStory(id, id !== 'paysim' || built.has(id)));
    }),
    http.post(`${base}/datasets/:id/cube`, ({ params }) => {
      built.add(String(params.id));
      return HttpResponse.json({ dataset: String(params.id), version: 1, status: 'building', workers: 2, minutes: 30 }, { status: 202 });
    }),
  ];
}
