import { http, HttpResponse, type HttpHandler } from 'msw';
import { parse } from 'yaml';
import type { components } from '../api/schema';

type AppDetail = components['schemas']['AppDetail'];
type AppInstall = components['schemas']['AppInstall'];
type AppEnable = components['schemas']['AppEnable'];

interface Manifest {
  app: string;
  version: string;
  publisher: string;
  summary: string;
  default?: boolean;
  costPerRun?: string;
  provides?: {
    templates?: { name: string }[];
    channels?: { kind: string; name: string; runtime?: string }[];
    methods?: { kind: string; name: string; runtime?: string }[];
    connectors?: { name: string; runtime?: string }[];
    stages?: { stage: string; outcomes: string[]; output?: string }[];
  };
  config?: { key: string; secret?: boolean }[];
  permissions?: { secrets?: 'own'; network?: string[] }[];
}

const manifests = import.meta.glob('../../../apps/*/app.yaml', { query: '?raw', import: 'default', eager: true }) as Record<string, string>;

function readRuntime(m: Manifest): AppDetail['runtime'] {
  return m.provides?.stages ? 'glue' : readCodeRuntime(m);
}

function readCodeRuntime(m: Manifest): AppDetail['runtime'] {
  const p = m.provides ?? {};
  const parts = [...(p.channels ?? []), ...(p.methods ?? []), ...(p.connectors ?? [])];
  const runtime = parts.find((c) => c.runtime && c.runtime !== 'declarative')?.runtime;
  return runtime === 'lambda' || runtime === 'external' ? runtime : 'declarative';
}

function readStages(stages?: { stage: string; outcomes: string[]; output?: string }[]): { stages?: string[] } {
  return stages ? { stages: stages.map((st) => [st.stage, st.outcomes.join(','), st.output].filter(Boolean).join('/')) } : {};
}

function buildDetail(raw: string): AppDetail {
  const m = parse(raw) as Manifest;
  const p = m.provides ?? {};
  const join = (list?: { kind: string; name: string }[]) => (list ?? []).map((c) => `${c.kind}/${c.name}`);
  return {
    id: m.app, version: m.version, publisher: m.publisher, summary: m.summary, runtime: readRuntime(m),
    provides: {
      templates: (p.templates ?? []).map((t) => t.name), channels: join(p.channels), methods: join(p.methods),
      connectors: (p.connectors ?? []).map((c) => c.name), models: [], panels: [],
      ...readStages(p.stages),
    },
    config: (m.config ?? []).map((c) => ({ key: c.key, secret: c.secret === true })),
    permissions: m.permissions ?? [],
    manifestYaml: raw,
    ...(m.costPerRun ? { costPerRun: m.costPerRun } : {}),
    ...(m.default ? { installedByDefault: true, disabled: false } : {}),
  };
}

export function buildDemoCatalog(): AppDetail[] {
  return Object.values(manifests).map(buildDetail).sort((a, b) => a.id.localeCompare(b.id));
}

export interface AppState {
  catalog: AppDetail[];
  installs: Record<string, AppInstall>;
  enables: Record<string, AppEnable[]>;
}

function buildInstall(app: AppDetail): AppInstall {
  return { appId: app.id, version: app.version, registryVersion: 1, installedBy: 'demo@example.com', installedAt: '2026-12-10T08:00:00Z', runtime: app.runtime };
}

export function createAppState(installed: string[] = ['catalog-fill', 'review-request']): AppState {
  const catalog = buildDemoCatalog();
  const installs = Object.fromEntries(catalog.filter((a) => installed.includes(a.id) || a.installedByDefault).map((a) => [a.id, a.installedByDefault ? { ...buildInstall(a), installedBy: 'ceap' } : buildInstall(a)]));
  return { catalog, installs, enables: {} };
}

export function findTemplateApp(state: AppState, template: string): string | undefined {
  return state.catalog.find((a) => a.provides.templates.includes(template))?.id;
}

function buildError(status: number, code: string, message: string) {
  return HttpResponse.json({ code, message, details: [] }, { status });
}

function attachInstall(state: AppState, app: AppDetail): AppDetail {
  const installed = state.installs[app.id];
  return installed ? { ...app, installed } : { ...app, installed: undefined };
}

function summarize(app: AppDetail) {
  return { id: app.id, version: app.version, publisher: app.publisher, summary: app.summary, runtime: app.runtime, provides: app.provides, costPerRun: app.costPerRun, installed: app.installed, installedByDefault: app.installedByDefault, disabled: app.disabled };
}

function markDisabled(state: AppState, id: string, disabled: boolean) {
  const entry = state.catalog.find((a) => a.id === id);
  if (entry?.installedByDefault) entry.disabled = disabled;
}

function uninstall(state: AppState, id: string) {
  markDisabled(state, id, true);
  for (const program of Object.keys(state.enables)) {
    state.enables[program] = state.enables[program].filter((e) => e.appId !== id);
  }
  delete state.installs[id];
}

function buildCatalogHandlers(base: string, state: AppState): HttpHandler[] {
  const find = (id: unknown) => state.catalog.find((a) => a.id === String(id));
  return [
    http.get(`${base}/apps`, () => HttpResponse.json({ items: state.catalog.map((a) => summarize(attachInstall(state, a))) })),
    http.get(`${base}/apps/:id`, ({ params }) => {
      const app = find(params.id);
      return app ? HttpResponse.json(attachInstall(state, app)) : buildError(404, 'not_found', 'app not found');
    }),
    http.post(`${base}/apps/:id/install`, ({ params }) => {
      const app = find(params.id);
      if (!app) return buildError(404, 'not_found', 'app not found');
      if (state.installs[app.id]) return buildError(409, 'app_installed', 'app is already installed');
      state.installs[app.id] = buildInstall(app);
      markDisabled(state, app.id, false);
      const signingKey = app.runtime === 'external' ? { signingKey: 'demo-signing-key' } : {};
      return HttpResponse.json({ ...state.installs[app.id], ...signingKey });
    }),
    http.delete(`${base}/apps/:id/install`, ({ params }) => {
      if (!state.installs[String(params.id)]) return buildError(404, 'not_found', 'app is not installed');
      uninstall(state, String(params.id));
      return new HttpResponse(null, { status: 204 });
    }),
    http.put(`${base}/apps/:id/config`, async ({ params, request }) => {
      const install = state.installs[String(params.id)];
      if (!install) return buildError(404, 'not_found', 'app is not installed');
      const body = (await request.json()) as { values?: Record<string, string>; secrets?: Record<string, string> };
      const secretsSet = [...new Set([...(install.secretsSet ?? []), ...Object.keys(body.secrets ?? {})])].sort();
      state.installs[install.appId] = { ...install, config: body.values ?? {}, secretsSet };
      return new HttpResponse(null, { status: 204 });
    }),
  ];
}

function buildEnableHandlers(base: string, state: AppState): HttpHandler[] {
  return [
    http.get(`${base}/programs/:id/apps`, ({ params }) => HttpResponse.json({ items: state.enables[String(params.id)] ?? [] })),
    http.put(`${base}/programs/:id/apps/:appId`, ({ params }) => {
      const program = String(params.id);
      const appId = String(params.appId);
      if (!state.installs[appId]) return buildError(400, 'app_not_installed', 'install the app in this stage before you enable it');
      const rest = (state.enables[program] ?? []).filter((e) => e.appId !== appId);
      state.enables[program] = [...rest, { appId, enabledBy: 'demo@example.com', enabledAt: '2026-12-10T09:10:00Z' }];
      return new HttpResponse(null, { status: 204 });
    }),
    http.delete(`${base}/programs/:id/apps/:appId`, ({ params }) => {
      const program = String(params.id);
      const before = state.enables[program] ?? [];
      state.enables[program] = before.filter((e) => e.appId !== String(params.appId));
      if (before.length === state.enables[program].length) return buildError(404, 'not_found', 'app is not enabled for the program');
      return new HttpResponse(null, { status: 204 });
    }),
  ];
}

export function buildAppHandlers(base: string, state: AppState = createAppState()): HttpHandler[] {
  return [...buildCatalogHandlers(base, state), ...buildEnableHandlers(base, state)];
}
