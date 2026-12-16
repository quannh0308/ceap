import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';
import { buildShareHandlers, createShareState, type ShareState } from './orgShare';

const DEMO_REFUSALS = { days: 7, total: 12, operations: [{ operation: 'GetDataBrain', count: 7 }, { operation: 'ListDatasets', count: 5 }] };

type Unit = components['schemas']['Unit'];
type Member = components['schemas']['Member'];
type Role = components['schemas']['Role'];

interface DemoUnit {
  id: string;
  parent?: string;
  name: string;
  kind: string;
}

export interface OrgState {
  me: string;
  units: DemoUnit[];
  roles: { sub: string; unit: string; role: Role }[];
  people: { sub: string; email: string }[];
  mode: 'off' | 'log' | 'on';
  share?: ShareState;
}

const RANK: Role[] = ['viewer', 'analyst', 'scientist', 'approver', 'admin'];

export function createOrgState(me = 'linh'): OrgState {
  const people = ['linh', 'mai', 'tuan', 'khoa', 'an'].map((sub) => ({ sub, email: `${sub}@example.com` }));
  return {
    me,
    people,
    mode: 'log',
    units: [
      { id: 'u_root', name: 'Example Group', kind: 'organization' },
      { id: 'u_retail', parent: 'u_root', name: 'Retail', kind: 'business unit' },
      { id: 'u_orders', parent: 'u_retail', name: 'Orders and delivery', kind: 'team' },
      { id: 'u_care', parent: 'u_retail', name: 'Customer care', kind: 'team' },
      { id: 'u_payments', parent: 'u_root', name: 'Payments', kind: 'business unit' },
      { id: 'u_fraud', parent: 'u_payments', name: 'Fraud', kind: 'team' },
    ],
    roles: [
      { sub: 'linh', unit: 'u_root', role: 'admin' },
      { sub: 'khoa', unit: 'u_retail', role: 'viewer' },
      { sub: 'mai', unit: 'u_care', role: 'admin' },
      { sub: 'tuan', unit: 'u_care', role: 'scientist' },
      { sub: 'an', unit: 'u_fraud', role: 'scientist' },
    ],
  };
}

function pathOf(state: OrgState, id: string): string[] {
  const unit = state.units.find((u) => u.id === id);
  return unit?.parent ? [...pathOf(state, unit.parent), id] : [id];
}

function gripOn(state: OrgState, sub: string, id: string): { role: Role; from: string } | undefined {
  const path = pathOf(state, id);
  return state.roles
    .filter((r) => r.sub === sub && path.includes(r.unit))
    .sort((a, b) => RANK.indexOf(b.role) - RANK.indexOf(a.role))
    .map((r) => ({ role: r.role, from: r.unit }))[0];
}

function viewUnit(state: OrgState, u: DemoUnit): Unit | undefined {
  const path = pathOf(state, u.id);
  const grip = gripOn(state, state.me, u.id);
  const base = { id: u.id, name: u.name, kind: u.kind, parent: u.parent, path, depth: path.length };
  if (grip) return { ...base, inReach: true, memberCount: state.roles.filter((r) => r.unit === u.id).length, role: grip.role, roleFrom: grip.from };
  const above = state.units.some((x) => gripOn(state, state.me, x.id) && pathOf(state, x.id).includes(u.id));
  return above ? { ...base, inReach: false } : undefined;
}

const DEMO_OWN: Record<string, { datasets: number; rows: number; models: number; attention: number; memosWaiting: number }> = {
  u_orders: { datasets: 3, rows: 245042, models: 3, attention: 0, memosWaiting: 1 },
  u_care: { datasets: 2, rows: 198665, models: 1, attention: 1, memosWaiting: 0 },
  u_fraud: { datasets: 1, rows: 5000, models: 1, attention: 0, memosWaiting: 0 },
};

function rollupOf(state: OrgState, id: string): NonNullable<Unit['rollup']> {
  const own = DEMO_OWN[id] ?? { datasets: 0, rows: 0, models: 0, attention: 0, memosWaiting: 0 };
  const sum = { ...own, members: state.roles.filter((r) => r.unit === id).length, spendUsd: 0 };
  for (const child of state.units.filter((u) => u.parent === id)) {
    const c = rollupOf(state, child.id);
    sum.datasets += c.datasets; sum.rows += c.rows; sum.models += c.models; sum.attention += c.attention; sum.memosWaiting += c.memosWaiting; sum.members += c.members;
  }
  const spent = state.share?.spent[id];
  sum.spendUsd = spent ? Math.round((spent.ai + spent.glue) * 100) / 100 : 0;
  return { ...sum, pins: { members: '', datasets: '', rows: '', models: '', attention: '', memosWaiting: '', spendUsd: '' } };
}

function ownerOf(state: OrgState, kind: string, id: string) {
  const o = state.share?.objects.find((x) => x.kind === kind && x.id === id) ?? { kind, id, unit: 'u_root' };
  const names = pathOf(state, o.unit).map((u) => state.units.find((x) => x.id === u)?.name ?? u);
  return { kind, id, unit: o.unit, unitName: names.at(-1)!, unitPath: names, ...('steward' in o && o.steward ? { steward: o.steward, stewardEmail: `${o.steward}@example.com` } : {}) };
}

export function listDemoUnits(state: OrgState): Unit[] {
  return state.units.map((u) => viewUnit(state, u)).filter((u): u is Unit => u !== undefined);
}

function listMembers(state: OrgState, id: string): Member[] {
  const path = pathOf(state, id);
  const nameOf = (unit: string) => state.units.find((u) => u.id === unit)?.name ?? unit;
  return path.flatMap((unit) => state.roles.filter((r) => r.unit === unit).map((r) => ({
    sub: r.sub, email: `${r.sub}@example.com`, unit, unitName: nameOf(unit), role: r.role, inherited: unit !== id,
  })));
}

function refuse(status: number, code: string, message: string) {
  return HttpResponse.json({ code, message, details: [] }, { status });
}

function buildMemberHandlers(base: string, state: OrgState): HttpHandler[] {
  return [
    http.get(`${base}/org/units/:id/members`, ({ params }) => {
      const unit = listDemoUnits(state).find((u) => u.id === params.id && u.inReach);
      if (!unit) return refuse(404, 'not_found', 'not found');
      const admin = unit.role === 'admin';
      return HttpResponse.json({ unit, items: listMembers(state, unit.id), people: admin ? state.people : [], canAdminister: admin });
    }),
    http.put(`${base}/org/units/:id/members/:sub`, async ({ params, request }) => {
      const { role } = (await request.json()) as { role: Role };
      if (gripOn(state, state.me, String(params.id))?.role !== 'admin') return refuse(403, 'forbidden', 'needs administer');
      state.roles = [...state.roles.filter((r) => !(r.sub === params.sub && r.unit === params.id)), { sub: String(params.sub), unit: String(params.id), role }];
      return HttpResponse.json(listMembers(state, String(params.id)).find((m) => m.sub === params.sub && !m.inherited));
    }),
    http.delete(`${base}/org/units/:id/members/:sub`, ({ params }) => {
      state.roles = state.roles.filter((r) => !(r.sub === params.sub && r.unit === params.id));
      return new HttpResponse(null, { status: 204 });
    }),
  ];
}

export function buildOrgHandlers(base: string, state: OrgState = createOrgState()): HttpHandler[] {
  const org = { id: 'default', name: 'Example Group', root: 'u_root', created: '2026-12-16T09:00:00Z' };
  return [
    http.get(`${base}/org/units`, () => HttpResponse.json({ org, items: listDemoUnits(state) })),
    http.post(`${base}/org/units`, async ({ request }) => {
      const body = (await request.json()) as { parent: string; name: string; kind: string };
      const id = `u_${body.name.toLowerCase().replace(/[^a-z0-9]+/g, '_')}`;
      state.units.push({ id, parent: body.parent, name: body.name, kind: body.kind });
      return HttpResponse.json(viewUnit(state, state.units.at(-1)!), { status: 201 });
    }),
    http.get(`${base}/org/tree`, () => HttpResponse.json({ org, items: listDemoUnits(state).map((u) => (u.inReach ? { ...u, rollup: rollupOf(state, u.id) } : u)) })),
    http.get(`${base}/objects/:kind/:id/owner`, ({ params }) => HttpResponse.json(ownerOf(state, String(params.kind), String(params.id)))),
    http.get(`${base}/me/units`, () => HttpResponse.json({ person: { sub: state.me, email: `${state.me}@example.com` }, roles: [], units: listDemoUnits(state), org })),
    http.get(`${base}/org/enforce`, () => HttpResponse.json({ mode: state.mode, ...(state.mode === 'off' ? {} : { refusals: DEMO_REFUSALS }) })),
    ...buildMemberHandlers(base, state),
    ...buildShareHandlers(base, (state.share ??= createShareState()), {
      name: (id) => state.units.find((u) => u.id === id)?.name ?? id,
      path: (id) => pathOf(state, id),
      admin: (id) => RANK.indexOf(gripOn(state, state.me, id)?.role ?? 'viewer') >= RANK.indexOf('approver'),
    }),
  ];
}
