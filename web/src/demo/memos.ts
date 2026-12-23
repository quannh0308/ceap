import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';
import { pinDemo } from './workbench';

type Memo = components['schemas']['Memo'];
type Report = components['schemas']['Report'];
type AuditEntry = components['schemas']['AuditEntry'];
type ModelRow = components['schemas']['ModelRow'];

export interface DocState {
  memos: Record<string, Memo>;
  reports: Record<string, Report>;
  audit: AuditEntry[];
}

export function createDocState(): DocState {
  return { memos: {}, reports: {}, audit: [] };
}

const tag = (id: string) => `{pin:${id}}`;

function number(family: string, label: string, value: number, unit: string, text: string) {
  return { pin: pinDemo(family, label, value, unit), label, value, unit, text };
}

export function buildDemoMemo(family: string, goal: string, now: string): Memo {
  const base = number(family, 'base rate', 0.147, 'share', '14.7%');
  const examples = number(family, 'examples', 98673, 'count', '98,673');
  const treated = number(family, 'orders treated', 52, 'count', '52');
  const chance = number(family, 'chance', 0.598, 'share', '59.8%');
  const mid = number(family, 'expected bad reviews', 31, 'count', '31');
  const low = number(family, 'low end', 24, 'count', '24');
  const high = number(family, 'high end', 38, 'count', '38');
  const slow = number(family, 'rate of the band delivered in 21 to 70 days', 0.158, 'share', '15.8%');
  const cmid = number(family, 'cautious case: expected bad reviews', 8.2, 'count', '8.2');
  const clow = number(family, 'cautious case: low end', 4, 'count', '4');
  const chigh = number(family, 'cautious case: high end', 14, 'count', '14');
  const bars = [['delivered in 1 to 4 days', 0.072], ['delivered in 9 to 10 days', 0.091], ['delivered in 21 to 70 days', 0.158], ['not delivered when reviewed', 0.598]] as const;
  return {
    id: `${family.replace(/_/g, '-')}-${goal}`, version: 1, versions: 1, title: 'Fewer bad reviews', source: { kind: 'goal', family, id: goal }, state: 'draft',
    frozenAt: now, words: 'ceap', summary: `Likely too high: about ${tag(mid.pin)} bad reviews in the ${tag(treated.pin)} orders if the rate holds (range ${tag(low.pin)} to ${tag(high.pin)}); about ${tag(cmid.pin)} in the cautious case.`,
    period: 'Data from 2016-09-04 to 2018-10-17. Open orders: placed in the 60 days before 2018-10-17, the last order date in the data, and not delivered by then.',
    outcomePin: pinDemo(family, 'expected bad reviews, if the rate holds', 31, 'count'),
    numbers: [base, examples, treated, chance, mid, low, high, slow, cmid, clow, chigh], changed: [],
    interval: { kind: 'predictive', mid: 31, low: 24, high: 38, pin: low.pin, likelyTooHigh: 'open orders get the rate of orders that were reviewed before delivery', text: 'About 31, range about 24 to 38.' },
    parts: [
      { key: 'problem', title: 'Problem', text: `The order gets a 1 or 2 star review: ${tag(base.pin)} of ${tag(examples.pin)} examples.` },
      { key: 'evidence', title: 'Evidence', text: 'Rate per band of the simple rule. Band rates are not calibrated chances.',
        charts: [{ title: 'Rate of bad reviews per rule band', pin: pinDemo(family, 'bands', 4), note: 'Band rates on the training examples.', bars: bars.map(([label, value]) => ({ label, value, highlight: label.startsWith('not') })) }] },
      { key: 'proposal', title: 'Proposal', text: `Start "Watch open orders at risk of a bad review": it reaches ${tag(treated.pin)} orders. The simple rule decides the order.`, items: [] },
      { key: 'outcome', title: 'Expected outcome', text: `This count is likely too high: open orders get the rate of orders that were reviewed before delivery. If the rate holds: about ${tag(mid.pin)} bad reviews in the ${tag(treated.pin)} orders open as of 2018-10-17, range about ${tag(low.pin)} to ${tag(high.pin)}. Cautious case, with the rate of the band "delivered in 21 to 70 days" (${tag(slow.pin)}): about ${tag(cmid.pin)}, range about ${tag(clow.pin)} to ${tag(chigh.pin)}. These are expected outcomes (${tag(treated.pin)} orders times a chance of ${tag(chance.pin)}), not the effect of the action.` },
      { key: 'risks', title: 'Risks', text: '', items: [`Small sample: ${tag(treated.pin)} records.`, 'Model health is not monitored yet.'] },
      { key: 'ask', title: 'Ask', text: `Approve the check for four weeks, or reject it. What it does: CEAP changes no order and contacts nobody; your support team decides what to do with each of the ${tag(treated.pin)} watched orders. At week four: count the orders that had the outcome and compare the count with the cases above. The action keeps no control group, so the outcomes show before and after, not the effect.` },
    ],
  };
}

export const DEMO_MODELS: ModelRow[] = [
  { ref: 'low-score-risk@olist_orders', name: 'low-score-risk', path: 'learned', family: 'olist_orders', outcome: 'The order gets a 1 or 2 star review', verdict: 'The rule decides: the model finds 2.8% more than the rule (a relative gain), and the bar is 10%.', decider: 'rule',
    drives: [{ id: 'watch-late-orders', title: 'Watch open orders at risk of a bad review', state: 'suggested' }], atStake: { value: 3.6, unit: 'bad reviews spotted early', text: 'about 31 bad reviews spotted early in the 52 orders open now, one 60-day window (about 3.6 a week)' },
    trust: { trusted: true, flags: [] }, health: { state: 'watch', reason: 'Watch on data version 7 (planted): one feature moved beyond noise.', link: '/models/low-score-risk@olist_orders/health', dataVersion: 7 }, link: '/data/olist_orders/brain' },
  { ref: 'response-propensity', name: 'response-propensity', path: 'program', program: 'review-request', outcome: 'ranks the records of review-request', verdict: 'Not trusted yet: it learned from simulated answers, and version 4 failed its label checks (the health badge says which).', decider: 'none',
    drives: [], atStake: { unit: 'outcomes', text: 'Not counted: simulated answers' }, trust: { trusted: false, flags: ['simulated answers'] }, health: { state: 'attention', reason: 'Version 4 failed its label checks.' }, link: '/programs/review-request' },
];

function record(state: DocState, verb: string, text: string, to: string) {
  state.audit.unshift({ id: `a${state.audit.length + 1}`, at: new Date().toISOString(), unit: 'u_root', actor: 'demo', actorKind: 'person', verb, text, object: { kind: 'memo', id: to, label: text, to }, pins: [], legacy: false,
    happenedAfter: { kind: 'none', text: 'Nothing yet. CEAP shows it here once it exists.' } });
}

function applyMemoAction(m: Memo, body: { action: string; decision?: string }, entry: string): Memo {
  if (body.action === 'decide') {
    const decision = body.decision ?? 'approve';
    return { ...m, state: 'decided', decision, decided: { verb: `${decision}_memo`, text: `Decided on the memo: ${decision}`, at: new Date().toISOString(), who: 'demo@example.com', entry, version: m.version } };
  }
  return { ...m, state: body.action === 'share' && m.state !== 'decided' ? 'shared' : m.state };
}

function memoHandlers(base: string, state: DocState): HttpHandler[] {
  const summary = (m: Memo) => ({ id: m.id, title: m.title, state: m.state, version: m.version, frozenAt: m.frozenAt, line: m.summary });
  return [
    http.get(`${base}/memos`, () => HttpResponse.json({ items: Object.values(state.memos).map(summary) })),
    http.post(`${base}/memos`, async ({ request }) => {
      const body = (await request.json()) as { source: { family: string; id: string } };
      const m = buildDemoMemo(body.source.family, body.source.id, new Date().toISOString());
      state.memos[m.id] = m;
      return HttpResponse.json(m, { status: 201 });
    }),
    http.get(`${base}/memos/:id`, ({ params }) => (state.memos[String(params.id)] ? HttpResponse.json(state.memos[String(params.id)]) : HttpResponse.json({ code: 'not_found', message: 'no memo', details: [] }, { status: 404 }))),
    http.put(`${base}/memos/:id`, async ({ params, request }) => {
      const m = state.memos[String(params.id)];
      const body = (await request.json()) as { action: string; decision?: string };
      const next = applyMemoAction(m, body, `a${state.audit.length + 1}`);
      state.memos[m.id] = body.action === 'refresh' ? { ...next, version: m.version + 1, versions: m.versions + 1 } : next;
      record(state, body.action, `${body.action} the memo ${m.title}`, `/reports/memos/${m.id}`);
      return HttpResponse.json(state.memos[m.id]);
    }),
  ];
}

function reportHandlers(base: string, state: DocState): HttpHandler[] {
  const save = (id: string, body: { title: string; blocks: Report['blocks'] }, version: number) => {
    state.reports[id] = { id, title: body.title, version, savedAt: new Date().toISOString(), blocks: body.blocks.map((b, i) => ({ ...b, id: b.id ?? `b${i + 1}`, typed: b.typed ?? (b.kind === 'text' && /\d/.test(b.text ?? '')) })) };
    return state.reports[id];
  };
  return [
    http.get(`${base}/reports`, () => HttpResponse.json({ items: Object.values(state.reports).map((r) => ({ id: r.id, title: r.title, version: r.version, savedAt: r.savedAt, blocks: r.blocks.length })) })),
    http.post(`${base}/reports`, async ({ request }) => HttpResponse.json(save(`report-${Object.keys(state.reports).length + 1}`, (await request.json()) as Report, 1), { status: 201 })),
    http.get(`${base}/reports/:id`, ({ params }) => HttpResponse.json(state.reports[String(params.id)])),
    http.delete(`${base}/reports/:id`, ({ params }) => {
      delete state.reports[String(params.id)];
      return new HttpResponse(null, { status: 204 });
    }),
    http.put(`${base}/reports/:id`, async ({ params, request }) => HttpResponse.json(save(String(params.id), (await request.json()) as Report, (state.reports[String(params.id)]?.version ?? 0) + 1))),
  ];
}

export function buildDocHandlers(base: string, state: DocState): HttpHandler[] {
  return [
    ...memoHandlers(base, state),
    ...reportHandlers(base, state),
    http.get(`${base}/models`, () => HttpResponse.json({ items: DEMO_MODELS })),
    http.get(`${base}/audit`, () => HttpResponse.json({ items: state.audit })),
  ];
}
