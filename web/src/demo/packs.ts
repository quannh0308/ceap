import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type DataHome = components['schemas']['DataHome'];
type FamilyPacks = components['schemas']['FamilyPacks'];
type SuggestedAction = components['schemas']['SuggestedAction'];

export type PackState = Record<string, string[]>;

const DEFAULTS = ['general@1.0.0', 'shop@1.0.0'];
const BANK = 'bank@1.0.0';

const SUGGESTIONS: Record<string, FamilyPacks['suggestion']> = {
  olist_orders: { pack: 'shop@1.0.0', reason: '29 of 29 columns match the shop pack' },
  paysim: { pack: BANK, reason: '11 of 11 columns match the bank pack' },
};

const PACKS: components['schemas']['RolePack'][] = [
  { id: BANK, name: 'bank', version: '1.0.0', summary: 'Retail bank clients, accounts, transactions, cards and loans.', domain: true,
    roles: [{ name: 'fraud_flag', kind: 'flag', describe: '1 when the transaction was fraud' }], outcomes: [{ name: 'fraud', label: 'The transaction is fraud', entity: 'transaction' }] },
  { id: 'general@1.0.0', name: 'general', version: '1.0.0', summary: 'Plain column kinds for any data.', domain: false, roles: [], outcomes: [] },
  { id: 'shop@1.0.0', name: 'shop', version: '1.0.0', summary: 'An online store: orders, lines, products, customers and reviews.', domain: false, roles: [], outcomes: [] },
];

const FRAUD_ACTION: SuggestedAction = {
  id: 'install-fraud-check', kind: 'program', by: 'ceap', title: 'Hold risky cash withdrawals: install Fraud check',
  why: "57 of 5,000 transactions are fraud (1.1%). CEAP's own models learn order outcomes only, so the Fraud check app learns this one. Fraud is 2.5x higher for cash withdrawal.",
  count: 5000, unit: 'transactions', rank: 1, state: 'suggested', link: '/apps/fraud-check',
};

function readPacks(state: PackState, id: string): FamilyPacks {
  const chosen = state[id];
  return { id, packs: chosen ?? DEFAULTS, confirmed: chosen !== undefined, ...(SUGGESTIONS[id] ? { suggestion: SUGGESTIONS[id] } : {}) };
}

export function applyPacks(state: PackState, home: DataHome): DataHome {
  if (home.id !== 'paysim') return { ...home, pages: { products: true, customers: true } };
  const out: DataHome = { ...home, pages: { products: false, customers: false },
    standsOut: [{ kind: 'rate', dataset: 'paysim', question: 'Why is fraud higher for cash withdrawals?', finding: 'Fraud is 2.5x higher for cash withdrawal: 2.8% against 1.1%.' }] };
  if (!state.paysim?.includes(BANK)) return out;
  return { ...out, actions: [FRAUD_ACTION, ...home.actions].slice(0, 3), answers: [
    { name: 'fraud', pack: BANK, label: 'The transaction is fraud', entity: 'transaction', state: 'can_learn', app: 'fraud-check', dataset: 'paysim',
      reason: "57 of 5,000 transactions are fraud (1.1%). CEAP's own models learn order outcomes only, so the Fraud check app learns this one", next: 'Install the Fraud check app' },
    { name: 'dormant-account', pack: BANK, label: 'No transaction in the 180 days after the cutoff date', entity: 'account', state: 'refused',
      reason: 'each account has 1 transaction (4,999 accounts in 5,000 rows), so no account has a later transaction to predict', next: 'Nothing to do: this label cannot be tested fairly on this data' },
    { name: 'cross-sell', pack: BANK, label: 'The account gets a first card within 365 days after the cutoff date', entity: 'account', state: 'missing',
      reason: 'needs a card table', next: 'Load a card table and confirm it' },
  ] };
}

export function buildPackHandlers(base: string, state: PackState): HttpHandler[] {
  return [
    http.get(`${base}/packs`, () => HttpResponse.json({ packs: PACKS })),
    http.get(`${base}/families/:id/packs`, ({ params }) => HttpResponse.json(readPacks(state, String(params.id)))),
    http.put(`${base}/families/:id/packs`, async ({ params, request }) => {
      const id = String(params.id);
      const body = (await request.json()) as { packs: string[] };
      state[id] = ['general@1.0.0', ...body.packs];
      return HttpResponse.json(readPacks(state, id));
    }),
  ];
}
