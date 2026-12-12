import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type DatasetCheck = components['schemas']['DatasetCheck'];
type Review = components['schemas']['CheckReview'];
type Insights = components['schemas']['DatasetInsights'];

export type CheckState = Record<string, DatasetCheck[]>;

const ROWS = 1_067_371;

const BUILT_IN: [DatasetCheck['kind'], string][] = [
  ['not_empty', 'Counts empty values in every column.'],
  ['unique_key', 'Counts rows whose key repeats, when the key is meant to be unique.'],
  ['non_negative', 'Counts negative values in count, amount and price columns.'],
  ['pattern', "Counts codes shaped unlike the column's usual codes."],
  ['fresh', 'Checks that the newest date moved forward since the previous version.'],
  ['volume', 'Counts rows on days with an unusual number of rows.'],
];

function proposed(checkId: string, kind: 'expected' | 'rule', column: string, rule: string, explain: string, matches: number): DatasetCheck {
  return { checkId, kind, column, rule, explain, source: 'proposed', status: 'proposed', matches, rows: ROWS };
}

export function createCheckState(): CheckState {
  return {
    online_retail_full: [
      proposed('proposed:5b1e0c2a9d', 'expected', 'quantity', "quantity < 0 AND invoice LIKE 'C%'", 'Invoices starting with C are cancellations, so their quantities are negative.', 19_494),
      proposed('proposed:a7f30d14e2', 'rule', 'stock_code', "regexp_like(stock_code, '^[0-9]{5}[A-Z]?$')", 'Product codes are five digits and an optional letter; codes such as POST, DOT and M are fees or notes.', 1_059_906),
      proposed('proposed:c94e61b830', 'expected', 'price', "price = 0 AND customer_id IS NULL", 'Lines with a zero price and no customer are stock adjustments, not sales.', 3_687),
    ],
  };
}

export function listBuiltIn(): DatasetCheck[] {
  return BUILT_IN.map(([kind, explain]) => ({ checkId: kind, kind, column: '', explain, source: 'built_in', status: 'built_in' }));
}

function coversFinding(c: DatasetCheck, f: Insights['findings'][number]): boolean {
  if (c.status !== 'accepted' || c.kind !== 'expected') return false;
  if (c.covers) return c.covers === f.checkId;
  return (f.kind === 'pattern' || f.kind === 'non_negative') && new RegExp(`\\b${f.column}\\b`).test(c.rule ?? '');
}

export function applyAccepted(insights: Insights, checks: DatasetCheck[]): Insights {
  const findings = insights.findings.map((f) => {
    const c = checks.find((x) => coversFinding(x, f));
    return c ? { ...f, fit: { kind: 'expected' as const, label: 'Expected', reason: c.explain }, source: c.source === 'proposed' ? ('proposed' as const) : f.source } : f;
  });
  return { ...insights, findings };
}

function review(c: DatasetCheck, body: Review): DatasetCheck {
  if (body.action === 'reject') return { ...c, status: 'rejected' };
  if (body.action === 'accept') return { ...c, status: 'accepted' };
  return { ...c, status: 'accepted', kind: body.kind ?? c.kind, rule: body.rule ?? c.rule, explain: body.explain?.trim() || c.explain, matches: undefined };
}

function badRule(rule: string | undefined): boolean {
  return !rule || rule.length > 500 || /;|--|\bselect\b|\bfrom\b/i.test(rule) || !/[<>=]|\blike\b|\bis\b|\bin\b|regexp_like/i.test(rule);
}

export function buildCheckHandlers(base: string, state: CheckState, findingIds: (id: string) => Insights['findings']): HttpHandler[] {
  return [
    http.get(`${base}/datasets/:id/checks`, ({ params }) => {
      const id = String(params.id);
      const all = state[id] ?? [];
      return HttpResponse.json({ id, builtIn: listBuiltIn(), proposed: all.filter((c) => c.status === 'proposed'), accepted: all.filter((c) => c.status === 'accepted') });
    }),
    http.put(`${base}/datasets/:id/checks/:checkId`, async ({ params, request }) => {
      const all = state[String(params.id)] ?? [];
      const i = all.findIndex((c) => c.checkId === String(params.checkId));
      if (i < 0) return HttpResponse.json({ code: 'not_found', message: 'check not found', details: [] }, { status: 404 });
      const body = (await request.json()) as Review;
      if (body.action === 'edit' && badRule(body.rule)) return HttpResponse.json({ code: 'invalid_request', message: 'check rule is not allowed: must be one true or false condition over this dataset', details: [] }, { status: 400 });
      all[i] = review(all[i], body);
      return HttpResponse.json(all[i]);
    }),
    http.post(`${base}/datasets/:id/findings/:checkId/expected`, ({ params }) => {
      const id = String(params.id);
      const f = findingIds(id).find((x) => x.checkId === String(params.checkId));
      if (!f) return HttpResponse.json({ code: 'not_found', message: 'finding not found', details: [] }, { status: 404 });
      const c: DatasetCheck = { checkId: `expected:${f.checkId}`, kind: 'expected', column: f.column, covers: f.checkId, explain: `Marked as expected by demo@example.com: ${f.sentence ?? f.explain}`, source: 'finding', status: 'accepted' };
      state[id] = [...(state[id] ?? []).filter((x) => x.checkId !== c.checkId), c];
      return HttpResponse.json(c);
    }),
  ];
}
