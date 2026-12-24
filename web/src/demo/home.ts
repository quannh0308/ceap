import { pinDemo } from './workbench';
import { http, HttpResponse, type HttpHandler, type JsonBodyType } from 'msw';
import type { components } from '../api/schema';
import { applyPacks, buildPackHandlers, type PackState } from './packs';

type DataHome = components['schemas']['DataHome'];
type SuggestedAction = components['schemas']['SuggestedAction'];
type ProductRow = components['schemas']['ProductRow'];
type DatasetProducts = components['schemas']['DatasetProducts'];
type DatasetCustomers = components['schemas']['DatasetCustomers'];
type StatusColumns = components['schemas']['StatusColumns'];

export interface HomeState {
  started: Record<string, { cadence?: string; products?: string[] }>;
  status: Record<string, boolean>;
  packs: PackState;
}

export function createHomeState(): HomeState {
  return { started: {}, status: {}, packs: {} };
}

const OLIST_TABLES = [
  { dataset: 'olist_orders', noun: 'order', name: 'Orders', rows: 99441, version: 1, role: 'orders', label: 'Orders and their status' },
  { dataset: 'olist_order_items', noun: 'order line', name: 'Order lines', rows: 112650, version: 1, role: 'lines', label: 'Order lines (product, price)' },
  { dataset: 'olist_products', noun: 'product', name: 'Products', rows: 32951, version: 1, role: 'products', label: 'Products and categories' },
  { dataset: 'olist_customers', noun: 'customer', name: 'Customers', rows: 99441, version: 1, role: 'customers', label: 'Customers and city' },
  { dataset: 'olist_order_reviews', noun: 'review', name: 'Reviews', rows: 99224, version: 1, role: 'reviews', label: 'Reviews and score' },
];

const REVIEW_SQL = "SELECT count(DISTINCT customer_id) FROM ceap.rollup_olist_orders_product WHERE reviews = 0 AND buyers > 0 -- versions: olist_orders 1, olist_order_items 1";

const OLIST_ACTIONS: SuggestedAction[] = [
  { id: 'campaign-reviews', kind: 'campaign', by: 'customers', title: 'Review campaign for products with none', why: '135 people own 141 products with no review.', evidence: REVIEW_SQL, count: 135, unit: 'people', rank: 1, state: 'suggested', cadence: 'daily', ask: 'review', holdout: 0.1, chance: 0.31, expectedValue: 42, model: 'review-likely@2', drivers: [{ feature: 'past_reviews', label: 'Reviews this buyer wrote before', weight: 0.41, direction: 'up' }, { feature: 'days_since_delivery', label: 'Days since delivery', weight: 0.27, direction: 'down' }, { feature: 'order_value', label: 'Order value', weight: 0.14, direction: 'up' }] },
  { id: 'request-customer_email', kind: 'data_request', by: 'source', title: 'Send customer emails', why: 'No customer can be reached today.', evidence: 'olist_customers has no contact column.', count: 99441, unit: 'customers', rank: 2, state: 'suggested' },
  { id: 'request-order_delivered_customer_date', kind: 'data_request', by: 'source', title: 'Send missing delivery dates', why: '3% of orders have no delivery date.', evidence: 'SELECT count(*) FROM ceap.ds_olist_orders WHERE order_delivered_customer_date IS NULL -- version 1', count: 2965, unit: 'orders', rank: 3, state: 'suggested' },
  { id: 'campaign-photos', kind: 'campaign', by: 'customers', title: 'Ask buyers for photos', why: 'Half of the products have only 1 photo.', evidence: 'SELECT count(*) FROM ceap.rollup_olist_orders_product WHERE photos <= 1', count: 16489, unit: 'products', rank: 4, state: 'suggested', cadence: 'weekly', ask: 'photo', holdout: 0.1, chance: 0.025, expectedValue: 412, model: 'review-likely@2', drivers: [{ feature: 'past_reviews', label: 'Reviews this buyer wrote before', weight: 0.41, direction: 'up' }, { feature: 'category', label: 'Product category', weight: 0.1, direction: 'mixed' }] },
  { id: 'status-columns', kind: 'status_columns', by: 'ceap', title: 'Write status columns on every order', why: 'Quality, segment, next action and last ask on each order.', count: 99441, unit: 'orders', rank: 5, state: 'suggested' },
  { id: 'check-review-before-delivery', kind: 'check', by: 'ceap', title: 'Flag reviews written before delivery', why: 'They may be early or fake.', evidence: 'SELECT count(*) FROM reviews r JOIN orders o USING (order_id) WHERE r.review_creation_date < o.order_delivered_customer_date', count: 5127, unit: 'reviews', rank: 6, state: 'suggested' },
];

function buildOlistHome(actions: SuggestedAction[]): DataHome {
  return {
    id: 'olist_orders',
    sentence: 'An online store: 99,441 orders from Sep 2016 to Oct 2018, in 5 linked tables.',
    family: { id: 'olist_orders', name: 'Olist store', tables: OLIST_TABLES.map((t) => ({ dataset: t.dataset, name: t.name, rows: t.rows, version: t.version, role: t.role })) },
    headline: [
      { label: 'orders', value: 99441 },
      { label: 'products', value: 32951, note: '162 with no review' },
      { label: 'customers', value: 96096, note: '2,997 came back' },
      { label: 'complete', value: 0.97, unit: 'share' },
    ],
    contains: OLIST_TABLES.map((t) => ({ label: t.label, dataset: t.dataset, rows: t.rows, noun: t.noun })),
    notes: ['Top category: bed, bath and table (11,115 items).', 'Most customers live in SP (42%).'],
    quality: {
      completeness: 0.97,
      issues: [
        { id: 'no-delivery-date', label: 'No delivery date', dataset: 'olist_orders', column: 'order_delivered_customer_date', count: 2965, unit: 'orders', share: 0.03, fixBy: 'source', actionId: 'request-order_delivered_customer_date' },
        { id: 'review-before-delivery', label: 'Review before delivery', dataset: 'olist_order_reviews', count: 5127, of: 99224, unit: 'reviews', share: 0.052, fixBy: 'ceap', actionId: 'check-review-before-delivery' },
        { id: 'no-email', label: 'No customer email', dataset: 'olist_customers', column: 'customer_email', count: 99441, unit: 'customers', share: 1, fixBy: 'source', actionId: 'request-customer_email' },
        { id: 'no-review', label: 'Products with no review', dataset: 'olist_order_items', count: 162, unit: 'products', share: 0.005, fixBy: 'customers', actionId: 'campaign-reviews' },
      ],
    },
    actions: actions.slice(0, 3),
  };
}

function buildPlainHome(id: string, name: string, rows: number, actions: SuggestedAction[]): DataHome {
  return {
    id,
    sentence: `${rows.toLocaleString('en-US')} rows in 1 table.`,
    family: { id, name, tables: [{ dataset: id, name, rows, version: 1, role: 'main' }] },
    headline: [{ label: 'rows', value: rows }, { label: 'complete', value: 0.92, unit: 'share' }],
    contains: [{ label: name, dataset: id, rows }],
    quality: { completeness: 0.92, issues: [{ id: 'no-customer', label: 'No customer ID', dataset: id, column: 'customer_id', count: Math.round(rows * 0.08), unit: 'rows', share: 0.08, fixBy: 'source', actionId: 'request-customer_id' }] },
    actions: actions.slice(0, 3),
  };
}

function plainActions(id: string, rows: number): SuggestedAction[] {
  return [
    { id: 'request-customer_id', kind: 'data_request', by: 'source', title: 'Send missing customer IDs', why: '8% of rows have no customer.', count: Math.round(rows * 0.08), unit: 'rows', rank: 1, state: 'suggested' },
    { id: 'campaign-reviews', kind: 'campaign', by: 'customers', title: 'Review campaign for products with none', why: 'Buyers could review what they bought.', count: Math.round(rows / 20), unit: 'people', rank: 2, state: 'blocked', blocked: 'no contact column', cadence: 'daily', ask: 'review' },
    { id: 'status-columns', kind: 'status_columns', by: 'ceap', title: `Write status columns on every row of ${id}`, why: 'Quality, segment and next action on each row.', count: rows, unit: 'rows', rank: 3, state: 'suggested' },
  ];
}

function markStarted(a: SuggestedAction, id: string, cadence?: string): SuggestedAction {
  if (a.kind !== 'campaign') return { ...a, state: 'done', link: `/data/${id}/details/adds` };
  return { ...a, state: 'running', cadence: cadence ?? a.cadence, programId: `${a.id}-${id}`, link: `/data/${id}/actions` };
}

function applyStarted(state: HomeState, id: string, actions: SuggestedAction[]): SuggestedAction[] {
  return actions.map((a) => {
    const started = state.started[`${id}/${a.id}`];
    const statusOn = a.kind === 'status_columns' && state.status[id];
    return started || statusOn ? markStarted(a, id, started?.cadence) : a;
  });
}

export function listDemoActions(state: HomeState, id: string, rows: number): SuggestedAction[] {
  return applyStarted(state, id, id === 'olist_orders' ? OLIST_ACTIONS : plainActions(id, rows));
}

export function buildDemoHome(state: HomeState, id: string, rows: number): DataHome {
  const actions = listDemoActions(state, id, rows);
  const home = applyPacks(state.packs, id === 'olist_orders' ? buildOlistHome(actions) : buildPlainHome(id, nameOf(id), rows, actions));
  return { ...home, headline: home.headline.map((h) => ({ ...h, pin: pinDemo(id, h.label, h.value, h.unit ?? 'count') })) };
}

function nameOf(id: string): string {
  const text = id.replace(/_/g, ' ');
  return text.charAt(0).toUpperCase() + text.slice(1);
}

const CATEGORIES = ['bed, bath and table', 'health and beauty', 'sports and leisure', 'furniture and decor', 'computers and accessories', 'housewares', 'watches and gifts', 'telephony'];

const FILTER_COUNTS: Record<string, number> = { all: 32951, no_review: 162, low_score: 1408, few_photos: 16489, incomplete: 611 };

function hexOf(n: number): string {
  let x = n + 0x9e3779b9;
  let out = '';
  for (let i = 0; i < 4; i += 1) {
    x = Math.imul(x ^ (x >>> 16), 0x45d9f3b);
    x = Math.imul(x ^ (x >>> 13), 0x45d9f3b) ^ i;
    out += (x >>> 0).toString(16).padStart(8, '0');
  }
  return out;
}

function pickFlags(filter: string, i: number): string[] {
  const base = filter === 'all' ? [] : [filter];
  if (i % 3 === 0 && filter !== 'few_photos') base.push('few_photos');
  return base;
}

function pickScore(flags: string[], reviews: number, i: number): number | undefined {
  if (reviews === 0) return undefined;
  return flags.includes('low_score') ? 2.4 : 3.6 + ((i * 7) % 14) / 10;
}

function pickNext(flags: string[], buyers: number): ProductRow['next'] {
  if (flags.includes('no_review')) return { label: `Ask ${buyers} buyers`, actionId: 'campaign-reviews' };
  return flags.includes('few_photos') ? { label: 'Ask for photos', actionId: 'campaign-photos' } : undefined;
}

export function buildDemoProduct(filter: string, i: number): ProductRow {
  const flags = pickFlags(filter, i);
  const units = Math.max(1, Math.round(527 / (1 + i / 3)));
  const none = flags.includes('no_review');
  const reviews = none ? 0 : Math.round(units * 0.85);
  const noReviewBuyers = none ? units : Math.round(units * 0.1);
  const photos = flags.includes('few_photos') ? 1 : 2 + (i % 4);
  const completeness = flags.includes('incomplete') ? 0.6 : 1;
  const base = { product: hexOf(i + filter.length * 100000), category: CATEGORIES[i % CATEGORIES.length], units, orders: units, buyers: units, revenue: units * (40 + (i % 9) * 11) };
  const risk = Math.round((0.04 + ((i * 37) % 29) / 100) * 1000) / 1000;
  return { ...base, reviews, score: pickScore(flags, reviews, i), noReviewBuyers, photos, completeness, risk, flags, next: pickNext(flags, noReviewBuyers) };
}

export function buildDemoProducts(id: string, url: URL): DatasetProducts {
  const filter = url.searchParams.get('filter') ?? 'all';
  const limit = Number(url.searchParams.get('limit') ?? 50);
  const offset = Number(url.searchParams.get('offset') ?? 0);
  const q = (url.searchParams.get('q') ?? '').toLowerCase();
  const filters = Object.entries(FILTER_COUNTS).map(([f, c]) => ({ filter: f, count: c }));
  const base = { id, state: 'ready', builtAt: '2026-12-10T08:30:00Z', versions: { olist_orders: 1, olist_order_items: 1 }, filters, limit, offset };
  if (q) {
    const rows = Array.from({ length: 200 }, (_, i) => buildDemoProduct(filter, i)).filter((r) => r.product.includes(q) || (r.category ?? '').includes(q));
    return { ...base, total: rows.length, rows: rows.slice(offset, offset + limit) };
  }
  const total = FILTER_COUNTS[filter] ?? 0;
  const rows = Array.from({ length: Math.max(0, Math.min(limit, total - offset)) }, (_, i) => buildDemoProduct(filter, offset + i));
  return { ...base, total, rows: sortRows(rows, url.searchParams.get('sort') ?? 'units') };
}

const SORT_KEYS: Record<string, (r: ProductRow) => number> = {
  units: (r) => r.units,
  revenue: (r) => r.revenue ?? 0,
  reviews: (r) => r.reviews,
  score: (r) => r.score ?? 0,
  no_review: (r) => r.noReviewBuyers,
  completeness: (r) => r.completeness,
};

function sortRows(rows: ProductRow[], sort: string): ProductRow[] {
  const key = SORT_KEYS[sort] ?? SORT_KEYS.units;
  return [...rows].sort((a, b) => key(b) - key(a));
}

function emptyProducts(id: string, state: string, reason: string): DatasetProducts {
  return { id, state, reason, total: 0, filters: [], limit: 25, offset: 0, rows: [] };
}

export function buildDemoCustomers(id: string): DatasetCustomers {
  if (id === 'paysim') return { id, state: 'unavailable', reason: 'This data has payments between accounts, not customers who buy.', people: 0, repeat: 0, segments: [] };
  return {
    id,
    state: 'ready',
    people: 96096,
    repeat: 2997,
    active90: 18205,
    active180: 35530,
    maxOrders: 17,
    contactable: 0,
    topRegion: { label: 'SP', share: 0.42 },
    segments: [
      { segment: 'champions', label: 'Champions', people: 2997, share: 0.031, actionId: 'campaign-reviews' },
      { segment: 'loyal', label: 'Loyal', people: 9610, share: 0.1 },
      { segment: 'new', label: 'New', people: 18205, share: 0.189 },
      { segment: 'at_risk', label: 'At risk', people: 26907, share: 0.28 },
      { segment: 'dormant', label: 'Dormant', people: 38377, share: 0.4 },
    ],
  };
}

const STATUS_COLUMNS = [
  { name: 'record_key', description: 'The order this row is about.' },
  { name: 'quality_flags', description: 'Problems CEAP found, such as no delivery date.' },
  { name: 'segment', description: 'The value segment of the customer.' },
  { name: 'next_action', description: 'What CEAP would do next for this order.' },
  { name: 'last_asked_at', description: 'When the customer was last asked.' },
  { name: 'campaign', description: 'The campaign that asked.' },
  { name: 'campaign_state', description: 'Asked, answered or held out.' },
  { name: 'written_at', description: 'When CEAP wrote this row.' },
];

export function buildDemoStatus(state: HomeState, id: string): StatusColumns {
  const enabled = state.status[id] ?? false;
  const sample = Array.from({ length: 20 }, (_, i) => ({ record_key: hexOf(i).slice(0, 12), quality_flags: i % 4 === 0 ? 'no_delivery_date' : '', segment: ['champions', 'loyal', 'new', 'at_risk', 'dormant'][i % 5], next_action: i % 3 === 0 ? 'ask_review' : 'none', last_asked_at: '', campaign: '', campaign_state: '', written_at: '2026-12-10T08:40:00Z' }));
  const live = enabled ? { table: `ceap.status_${id}`, lastWritten: '2026-12-10T08:40:00Z', rows: 99441, counts: [{ nextAction: 'ask_review', rows: 141 }, { nextAction: 'request_data', rows: 2965 }, { nextAction: 'none', rows: 96335 }], sample } : { rows: 0, counts: [], sample: [] };
  return { id, enabled, entity: id === 'olist_orders' ? 'order_id' : 'row', columns: STATUS_COLUMNS, ...live };
}

export function buildHomeHandlers(base: string, state: HomeState, rowsOf: (id: string) => number | undefined): HttpHandler[] {
  const missing = () => HttpResponse.json({ code: 'not_found', message: 'dataset not found', details: [] }, { status: 404 });
  const withRows = (id: string, reply: (rows: number) => JsonBodyType | undefined) => {
    const rows = rowsOf(id);
    const body = rows === undefined ? undefined : reply(rows);
    return body === undefined ? missing() : HttpResponse.json(body);
  };
  return [
    ...buildPackHandlers(base, state.packs),
    http.get(`${base}/datasets/:id/home`, ({ params }) => withRows(String(params.id), (rows) => buildDemoHome(state, String(params.id), rows))),
    http.get(`${base}/datasets/:id/actions`, ({ params }) => withRows(String(params.id), (rows) => ({ id: String(params.id), actions: listDemoActions(state, String(params.id), rows) }))),
    http.get(`${base}/datasets/:id/products`, ({ params, request }) => withRows(String(params.id), () => pickProducts(String(params.id), new URL(request.url)))),
    http.get(`${base}/datasets/:id/customers`, ({ params }) => withRows(String(params.id), () => buildDemoCustomers(String(params.id)))),
    http.get(`${base}/datasets/:id/status`, ({ params }) => withRows(String(params.id), () => buildDemoStatus(state, String(params.id)))),
    http.put(`${base}/datasets/:id/status`, async ({ params, request }) => {
      const id = String(params.id);
      state.status[id] = ((await request.json()) as { enabled: boolean }).enabled;
      return withRows(id, () => buildDemoStatus(state, id));
    }),
    http.post(`${base}/datasets/:id/actions/:actionId/start`, async ({ params, request }) => {
      const id = String(params.id);
      const body = (await request.json()) as { cadence?: string; products?: string[] };
      return withRows(id, (rows) => startDemoAction(state, id, String(params.actionId), body, rows));
    }),
  ];
}

function pickProducts(id: string, url: URL): DatasetProducts {
  if (id === 'olist_orders') return buildDemoProducts(id, url);
  if (id === 'paysim') return emptyProducts(id, 'unavailable', 'This data has no product column, so there is no product list.');
  return emptyProducts(id, 'building', 'CEAP is building the product list. This takes a few minutes.');
}

function startDemoAction(state: HomeState, id: string, actionId: string, body: { cadence?: string; products?: string[] }, rows: number): SuggestedAction | undefined {
  const known = listDemoActions(state, id, rows).find((a) => a.id === actionId);
  if (!known || known.state === 'blocked') return known;
  if (known.kind === 'status_columns') state.status[id] = true;
  state.started[`${id}/${actionId}`] ??= body;
  return listDemoActions(state, id, rows).find((a) => a.id === actionId);
}
