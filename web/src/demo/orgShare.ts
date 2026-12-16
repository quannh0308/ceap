import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Grant = components['schemas']['Grant'];
type Request = components['schemas']['InboxRequest'];
type LimitsInput = components['schemas']['LimitsInput'];

export interface ShareState {
  objects: { kind: string; id: string; unit: string; steward?: string; channelBeforeUnits?: string }[];
  grants: Grant[];
  limits: Record<string, LimitsInput>;
  spent: Record<string, { ai: number; glue: number; reserved: number }>;
  requests: Request[];
}

export interface ShareUnits {
  name: (id: string) => string;
  path: (id: string) => string[];
  admin: (id: string) => boolean;
}

export function createShareState(): ShareState {
  return {
    objects: [
      { kind: 'dataset', id: 'olist_order_reviews', unit: 'u_care', steward: 'tuan' },
      { kind: 'dataset', id: 'olist_orders', unit: 'u_orders' },
      { kind: 'dataset', id: 'paysim', unit: 'u_fraud', channelBeforeUnits: 'webhook' },
    ],
    grants: [
      { kind: 'dataset', id: 'olist_orders', unit: 'u_care', unitName: 'Customer care', ownerUnit: 'u_orders', ownerUnitName: 'Orders and delivery', level: 'read', joinHashed: false, expires: '2026-12-20T09:00:00Z', expiresSoon: true },
    ],
    limits: { u_root: { aiUsdMonth: 50, glueUsdMonth: 40 }, u_retail: { glueUsdMonth: 20, asksPerPerson30d: 4, quietHours: { from: 21, to: 7 } } },
    spent: { u_root: { ai: 3.1, glue: 6.4, reserved: 0.88 }, u_retail: { ai: 1.2, glue: 4.1, reserved: 0.44 }, u_care: { ai: 0.7, glue: 2.6, reserved: 0.44 } },
    requests: [
      { dataset: 'olist_order_reviews', needId: 'template:contact', what: 'customer email', status: 'open', by: 'an', at: '2026-12-16T08:00:00Z', unit: 'u_care', unitName: 'Customer care', steward: false },
    ],
  };
}

function nearest(state: ShareState, u: ShareUnits, id: string, key: keyof LimitsInput) {
  return [...u.path(id)].reverse().find((p) => state.limits[p]?.[key] !== undefined);
}

function limitsOf(state: ShareState, u: ShareUnits, id: string) {
  const budget = (kind: 'ai' | 'glue', key: 'aiUsdMonth' | 'glueUsdMonth') => {
    const from = nearest(state, u, id, key);
    const parent = u.path(id).length > 1 ? nearest(state, u, u.path(id).at(-2)!, key) : undefined;
    const s = state.spent[id] ?? { ai: 0, glue: 0, reserved: 0 };
    return { kind, limit: from ? (state.limits[from][key] as number) : undefined, from, fromName: from ? u.name(from) : undefined,
      parentLimit: parent ? (state.limits[parent][key] as number) : undefined, spent: s[kind], reserved: kind === 'glue' ? s.reserved : 0 };
  };
  const asksFrom = nearest(state, u, id, 'asksPerPerson30d');
  const quietFrom = u.path(id).filter((p) => state.limits[p]?.quietHours);
  const quiet = quietFrom.flatMap((p) => { const q = state.limits[p].quietHours!; const out = []; for (let h = q.from; h !== q.to; h = (h + 1) % 24) out.push(h); return out; });
  return { unit: id, unitName: u.name(id), own: state.limits[id] ?? {}, budgets: [budget('ai', 'aiUsdMonth'), budget('glue', 'glueUsdMonth')],
    asksPerPerson30d: asksFrom ? state.limits[asksFrom].asksPerPerson30d : undefined, asksFrom, quietHours: [...new Set(quiet)].sort((a, b) => a - b), quietFrom };
}

function ownedBy(state: ShareState, u: ShareUnits, id: string) {
  return state.objects.filter((o) => u.path(o.unit).includes(id)).map((o) => ({
    ...o, unitName: u.name(o.unit), grants: state.grants.filter((g) => g.kind === o.kind && g.id === o.id),
  }));
}

export function buildShareHandlers(base: string, state: ShareState, u: ShareUnits): HttpHandler[] {
  return [
    http.get(`${base}/org/units/:id/limits`, ({ params }) => HttpResponse.json(limitsOf(state, u, String(params.id)))),
    http.put(`${base}/org/units/:id/limits`, async ({ params, request }) => {
      state.limits[String(params.id)] = (await request.json()) as LimitsInput;
      return HttpResponse.json(limitsOf(state, u, String(params.id)));
    }),
    http.get(`${base}/org/units/:id/objects`, ({ params }) => HttpResponse.json({ items: ownedBy(state, u, String(params.id)) })),
    http.get(`${base}/org/units/:id/received`, ({ params }) => HttpResponse.json({ items: state.grants.filter((g) => u.path(String(params.id)).includes(g.unit)) })),
    http.put(`${base}/datasets/:id/owner`, async ({ params, request }) => {
      const body = (await request.json()) as { unit?: string; steward?: string };
      const o = state.objects.find((x) => x.id === params.id)!;
      Object.assign(o, body.unit ? { unit: body.unit } : {}, body.steward ? { steward: body.steward } : {});
      return HttpResponse.json({ kind: o.kind, id: o.id, unit: o.unit, unitName: u.name(o.unit), steward: o.steward });
    }),
    http.put(`${base}/objects/:kind/:id/grants/:unit`, async ({ params, request }) => {
      const body = (await request.json()) as { level?: 'read' | 'use' };
      const o = state.objects.find((x) => x.id === params.id)!;
      const g: Grant = { kind: String(params.kind), id: String(params.id), unit: String(params.unit), unitName: u.name(String(params.unit)), ownerUnit: o.unit,
        ownerUnitName: u.name(o.unit), level: body.level ?? 'read', joinHashed: false, expires: '2027-03-16T09:00:00Z', expiresSoon: false };
      state.grants = [...state.grants.filter((x) => !(x.id === g.id && x.unit === g.unit)), g];
      return HttpResponse.json(g);
    }),
    http.delete(`${base}/objects/:kind/:id/grants/:unit`, ({ params }) => {
      state.grants = state.grants.filter((g) => !(g.id === params.id && g.unit === params.unit));
      return new HttpResponse(null, { status: 204 });
    }),
    http.get(`${base}/org/inbox`, () => HttpResponse.json({ requests: state.requests.filter((r) => r.status === 'open' && u.admin(r.unit)), notices: [] })),
    http.post(`${base}/org/inbox/:dataset/:needId`, async ({ params, request }) => {
      const { status } = (await request.json()) as { status: string };
      const r = state.requests.find((x) => x.dataset === params.dataset && x.needId === params.needId)!;
      Object.assign(r, { status, answeredBy: 'you' });
      return HttpResponse.json(r);
    }),
  ];
}
