import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type DataBrief = components['schemas']['DataBrief'];
type Claim = components['schemas']['Claim'];
type GoalProposal = components['schemas']['GoalProposal'];
type GoalDecisionInput = components['schemas']['GoalDecisionInput'];

export interface BriefState {
  texts: Record<string, string[]>;
  decisions: Record<string, GoalProposal['decisions']>;
}

export function createBriefState(): BriefState {
  return { texts: {}, decisions: {} };
}

const SAVED_AT = '2026-12-15T09:00:00Z';

const PERSON: Claim = {
  id: 'c1', kind: 'definition', text: 'customer_id is one person', sentence: 'customer_id is one person.', table: 'olist_customers', columns: ['customer_id', 'customer_unique_id'],
  check: { result: 'contradicted', template: 'identity', detail: '99,441 customer_id values belong to 96,096 customer_unique_id values, so one customer_unique_id can have several customer_id values',
    numbers: [{ name: 'rows', value: 99441 }, { name: 'customer_id', value: 99441 }, { name: 'customer_unique_id', value: 96096 }],
    sql: 'SELECT count(*), count(DISTINCT CAST("customer_id" AS varchar)), count(DISTINCT CAST("customer_unique_id" AS varchar)) FROM (SELECT * FROM "ds_olist_customers" WHERE _dataset_version = 1) a' },
};
const GOAL: Claim = {
  id: 'c2', kind: 'goal', text: 'more reviews on products with none', sentence: 'We want more reviews on products with none.', columns: [],
  check: { result: 'confirmed', template: 'outcome', detail: 'CEAP already learns this outcome: The buyer writes a review with text', numbers: [] },
};
const LIMIT: Claim = {
  id: 'c3', kind: 'limit', text: 'weekly at most', sentence: 'Ask weekly at most.', columns: [],
  check: { result: 'confirmed', template: 'setting', detail: 'campaigns run weekly', numbers: [] },
};

function readClaims(text: string): Claim[] {
  return [PERSON, GOAL, LIMIT].filter((c) => text.includes(c.sentence.replace(/\.$/, '')));
}

export function buildDemoBrief(state: BriefState, id: string): DataBrief {
  const texts = state.texts[id] ?? [];
  const text = texts.at(-1);
  if (text === undefined) return { id, mode: 'data_only', state: 'none', reason: 'no brief yet, so CEAP works from the data alone', versions: [], claims: [] };
  const versions = texts.map((t, i) => ({ version: i + 1, savedAt: SAVED_AT, chars: t.length, author: 'demo@example.com' }));
  return { id, mode: 'brief', state: 'ready', text, version: texts.length, savedAt: SAVED_AT, author: 'demo@example.com', versions, claims: readClaims(text) };
}

const REVIEWS: GoalProposal = {
  goal: 'more-reviews', title: 'More reviews on products with none', source: 'data', state: 'open',
  summary: 'More reviews on products with none. CEAP would start the review campaign, daily. About 51 people who write a review expected among the treated records; a learned model ranks the records.',
  outcome: { name: 'review-writer', label: 'The buyer writes a review with text', state: 'built_in' },
  saw: [{ text: '162 product id values have no review; 141 people own 120 of them in 150 orders with no review.', source: 'data' }],
  actions: [{ id: 'campaign-reviews', title: 'Review campaign', kind: 'campaign', count: 135, unit: 'people', cadence: 'daily', state: 'suggested', note: 'as a test: no one is contacted until a contact column exists' }],
  expected: { decider: 'model', value: 51, noun: 'people who write a review', text: 'About 51 people who write a review expected among the treated records; a learned model ranks the records.' },
  risks: [], questions: [], limits: [],
  assumptions: ['A review with text helps the next buyer more than stars alone.', 'Asking the buyer is the cheapest way to get one.'], decisions: [],
  accept: { enabled: true, text: 'Accept starts: Review campaign, daily, 135 people, as a test: no one is contacted until a contact column exists.' },
};
const BAD: GoalProposal = {
  goal: 'cut-bad-reviews', title: 'Fewer bad reviews', source: 'data', state: 'open',
  summary: 'Fewer bad reviews. CEAP suggests: watch open orders at risk of a bad review. About 31 bad reviews spotted early expected among the treated records; the simple rule ranks the records, because the learned model did not meet the bar.',
  outcome: { name: 'low-score-risk', label: 'The order gets a 1 or 2 star review', state: 'built_in' },
  saw: [{ text: 'The days from order purchase timestamp to order delivered customer date change with review score: 21.3 at 1 and 10.7 at 5.', source: 'data' }],
  actions: [{ id: 'check-review-before-delivery', title: 'Watch open orders at risk of a bad review', kind: 'check', count: 52, unit: 'orders', state: 'suggested' }],
  expected: { decider: 'rule', value: 31, noun: 'bad reviews spotted early', text: 'About 31 bad reviews spotted early expected among the treated records; the simple rule ranks the records, because the learned model did not meet the bar.' },
  risks: ['The simple rule decides, because the learned model did not meet the bar.'], questions: [], limits: [],
  assumptions: ['A 1 or 2 star review is a bad review.', 'A late delivery is something the shop can act on.'], decisions: [],
  accept: { enabled: true, text: 'Accept records your decision and starts nothing: Watch open orders at risk of a bad review is not something CEAP can start from here.' },
};
const REPEAT: GoalProposal = {
  goal: 'more-repeat-buyers', title: 'More repeat buyers', source: 'data', state: 'open',
  summary: 'More repeat buyers. CEAP would start weekly win-back list for at risk customers. The simple rule ranks the records; no action reports an expected result yet.',
  outcome: { name: 'repurchase', label: 'The buyer orders again within 180 days', state: 'built_in' },
  saw: [{ text: '2,997 of 96,096 customer unique id values (3.1%) repeat in olist_customers; the most repeated has 17 rows.', source: 'data' }],
  actions: [{ id: 'segment-at_risk', title: 'Weekly win-back list for at risk customers', kind: 'program', count: 9000, unit: 'people', state: 'suggested' }],
  expected: { decider: 'rule', text: 'The simple rule ranks the records; no action reports an expected result yet.' },
  risks: ['The simple rule decides, because the learned model did not meet the bar.'], questions: [], limits: [],
  assumptions: ['A second order within 180 days counts as a repeat.', 'customer_unique_id names one person; customer_id does not.'], decisions: [],
  accept: { enabled: true, text: 'Accept records your decision and starts nothing: Weekly win-back list for at risk customers is not something CEAP can start from here.' },
};

function shapeByBrief(brief: DataBrief): GoalProposal[] {
  const ids = new Set(brief.claims.map((c) => c.id));
  const limit = (applies: boolean) => ({ text: LIMIT.sentence, setting: 'cadence', value: 'weekly', enforced: true, applies, reason: 'campaigns run weekly' });
  const weekly = (p: GoalProposal): GoalProposal => {
    if (!ids.has('c3')) return p;
    const campaign = p.actions.some((a) => a.kind === 'campaign');
    return { ...p, limits: [limit(campaign)], actions: p.actions.map((a) => (a.kind === 'campaign' ? { ...a, cadence: 'weekly' } : a)),
      summary: p.summary?.replace(', daily.', ', weekly.'), accept: { ...p.accept, text: p.accept.text.replace(', daily,', ', weekly,') } };
  };
  const reviews = ids.has('c2') ? { ...REVIEWS, goal: 'more-reviews-on-products-with-none', source: 'both', claims: ['c2'], saw: [...REVIEWS.saw] } : REVIEWS;
  const repeat = ids.has('c1') ? { ...REPEAT, claims: ['c1'] } : REPEAT;
  return [weekly(reviews), weekly(BAD), weekly(repeat)];
}

export function buildDemoProposals(state: BriefState, id: string): components['schemas']['DataProposals'] {
  const brief = buildDemoBrief(state, id);
  const base = id === 'olist_orders' ? shapeByBrief(brief) : [];
  const proposals = base.map((p) => {
    const decisions = state.decisions[`${id}/${p.goal}`] ?? [];
    const last = decisions.at(-1)?.decision;
    const states: Record<string, string> = { accept: 'accepted', edit: 'edited', reject: 'rejected' };
    return { ...p, decisions, state: last ? states[last] : 'open' };
  });
  const reason = brief.mode === 'data_only' ? 'no brief yet, so CEAP proposes goals from the data alone and states its assumptions' : undefined;
  return { id, mode: brief.mode, state: brief.state, reason, proposals, ...demoBusiness(id) };
}

/** demoBusiness is the business action the demo's order table makes from its ranked answer, with its ask check. */
function demoBusiness(id: string): Pick<components['schemas']['DataProposals'], 'business' | 'ask' | 'businessReason'> {
  if (id !== 'olist_orders') return { business: [], businessReason: 'the data story is not built yet, and the questions read the same cube' };
  return {
    business: [{
      id: 'forecast', goal: 'know where the money moves', rank: 1, lever: 'forecast', kind: 'plan', title: 'Plan cash by the type that moves the most money',
      where: 'the types the answer names', effect: 'Effect unknown, needs a test.', who: 'you, the finance', next: 'holdout test', questionId: 'amount_type',
      evidence: [], saw: ['Share of payment value by payment type: credit_card 78.3% (76,795 of rows); boleto 17.9% (19,784 of rows).'], score: 0.234,
    }],
    ask: { mode: 'route', personKey: 'customer_id', text: 'This data names each customer by customer_id but holds no email or phone. CEAP cannot message them. It can send the list to your system through the Route action, with a holdout.',
      possible: ['send the list of customers to your system through Route, with a holdout', 'follow one customer across rows'], notPossible: ['send a personal message from CEAP'] },
  };
}

function refuseDecision(found: GoalProposal, body: GoalDecisionInput) {
  const broken = body.cadence === 'daily' && found.limits.some((l) => l.enforced && l.setting === 'cadence' && l.value === 'weekly');
  if (!broken && (body.decision !== 'accept' || found.accept.enabled)) return undefined;
  const reason = broken ? 'daily breaks your limit "Ask weekly at most."' : found.accept.text;
  return HttpResponse.json({ code: 'invalid_request', message: reason, details: [{ field: broken ? 'cadence' : 'decision', reason }] }, { status: 400 });
}

function recordDecision(found: GoalProposal, body: GoalDecisionInput): GoalProposal['decisions'][number] {
  const campaigns = body.decision === 'accept' ? found.actions.filter((a) => a.kind === 'campaign') : [];
  const started = campaigns.length > 0 ? { started: campaigns.map((a) => a.id), startedTitles: campaigns.map((a) => a.title) } : {};
  return { decision: body.decision, at: new Date().toISOString(), cadence: body.cadence, note: body.note, ...started };
}

export function buildBriefHandlers(base: string, state: BriefState, known: (id: string) => boolean): HttpHandler[] {
  const missing = () => HttpResponse.json({ code: 'not_found', message: 'dataset not found', details: [] }, { status: 404 });
  return [
    http.get(`${base}/datasets/:id/brief`, ({ params }) => (known(String(params.id)) ? HttpResponse.json(buildDemoBrief(state, String(params.id))) : missing())),
    http.put(`${base}/datasets/:id/brief`, async ({ params, request }) => {
      const id = String(params.id);
      if (!known(id)) return missing();
      const { text } = (await request.json()) as { text: string };
      state.texts[id] = [...(state.texts[id] ?? []), text.trim()];
      return HttpResponse.json(buildDemoBrief(state, id));
    }),
    http.get(`${base}/datasets/:id/claims`, ({ params }) => {
      const b = buildDemoBrief(state, String(params.id));
      return HttpResponse.json({ id: b.id, mode: b.mode, state: b.state, claims: b.claims });
    }),
    http.get(`${base}/datasets/:id/proposals`, ({ params }) => (known(String(params.id)) ? HttpResponse.json(buildDemoProposals(state, String(params.id))) : missing())),
    http.post(`${base}/datasets/:id/proposals/:goal/decision`, async ({ params, request }) => {
      const id = String(params.id);
      const body = (await request.json()) as GoalDecisionInput;
      const key = `${id}/${String(params.goal)}`;
      const found = buildDemoProposals(state, id).proposals.find((p) => p.goal === params.goal);
      if (!found) return HttpResponse.json({ code: 'not_found', message: 'proposal not found', details: [] }, { status: 404 });
      const refused = refuseDecision(found, body);
      if (refused) return refused;
      state.decisions[key] = [...(state.decisions[key] ?? []), recordDecision(found, body)];
      return HttpResponse.json(buildDemoProposals(state, id).proposals.find((p) => p.goal === params.goal));
    }),
  ];
}
