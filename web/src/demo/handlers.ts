import { buildStoryHandlers } from './story';
import { buildDocHandlers, createDocState, type DocState } from './memos';
import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';
import { parse } from 'yaml';
import { buildDemoDatasets, demoColumns } from './fixtures';
import { applyAccepted, buildCheckHandlers, createCheckState, type CheckState } from './checks';
import { buildNeedHandlers, createNeedState, type NeedState } from './needs';
import { buildDemoInsights } from './insights';
import { buildDemoQuestions } from './questions';
import { buildTimelineHandlers } from './timeline';
import { demoTemplates } from './programs';
import { buildAppHandlers, createAppState, findTemplateApp, type AppState } from './apps';
import { buildHealthHandlers } from './health';
import { buildModelHandlers } from './models';
import { buildModelViewHandlers } from './modelView';
import { buildRunHandlers } from './runs';
import { buildAgentHandlers, createAgentState, type AgentState } from './agent';
import { buildHomeHandlers, createHomeState, type HomeState } from './home';
import { buildBrainHandlers, createBrainState, type BrainState } from './brain';
import { buildBriefHandlers, buildDemoProposals, createBriefState, type BriefState } from './briefs';
import { DEMO_MODELS } from './memos';
import { buildWorkbenchHandlers } from './workbench';
import { buildFlowHandlers } from './flows';
import { buildAskHandlers } from './asks';
import { buildOrgHandlers, createOrgState, type OrgState } from './org';
import { buildImportHandlers, createImportState, type ImportState } from './imports';
import { buildRecipeHandlers, createRecipesState, type RecipesState } from './recipes';
import { buildNavHandlers } from './nav';

type SchemaConfirmation = components['schemas']['SchemaConfirmation'];

type ProgramVersion = components['schemas']['ProgramVersion'];

export interface DemoState {
  datasets: ReturnType<typeof buildDemoDatasets>;
  programs: Record<string, ProgramVersion>;
  lastRunStatus?: Record<string, string>;
  runs: Record<string, components['schemas']['Run']>;
  nextRun: number;
  tokens: components['schemas']['Token'][];
  actions: Record<string, components['schemas']['ExecutorConfig']>;
  apps: AppState;
  checks: CheckState;
  needs?: NeedState;
  agent?: AgentState;
  home?: HomeState;
  brain?: BrainState;
  briefs?: BriefState;
  docs?: DocState;
  org?: OrgState;
  imports?: ImportState;
  recipes?: RecipesState;
  joins: Record<string, string[]>;
}

function buildProgram(id: string, version: number, specYaml: string, gapsSql: string): ProgramVersion {
  const spec = parse(specYaml) as { dataset: string };
  return { id, version, hash: `demo${version}`, specYaml, gapsSql, datasetId: spec.dataset, createdBy: 'demo@example.com', createdAt: '2026-12-10T09:00:00Z' };
}

export function createDemoState(): DemoState {
  const programs = Object.fromEntries(Object.entries(demoTemplates).map(([id, t]) => [id, buildProgram(id, 1, t.specYaml, t.gapsSql)]));
  return { datasets: buildDemoDatasets(), programs, runs: {}, nextRun: 0, tokens: [], actions: {}, apps: createAppState(), checks: createCheckState(), joins: {} };
}

function notFound(what: string) {
  return HttpResponse.json({ code: 'not_found', message: `${what} not found`, details: [] }, { status: 404 });
}

function buildQuestionHandlers(base: string, state: DemoState): HttpHandler[] {
  return [
    http.get(`${base}/datasets/:id/questions`, ({ params }) => {
      const d = state.datasets[String(params.id)];
      return d ? HttpResponse.json(buildDemoQuestions(d.id, d.version, state.joins[d.id])) : notFound('dataset');
    }),
    http.post(`${base}/datasets/:id/links`, async ({ params, request }) => {
      const d = state.datasets[String(params.id)];
      const body = (await request.json()) as { dataset: string };
      if (!d) return notFound('dataset');
      state.joins[d.id] = [...(state.joins[d.id] ?? []), body.dataset];
      return HttpResponse.json(buildDemoQuestions(d.id, d.version, state.joins[d.id]));
    }),
  ];
}

export function buildDatasetHandlers(base: string, state: DemoState): HttpHandler[] {
  return [
    http.get(`${base}/health`, () => HttpResponse.json({ status: 'ok', stage: 'demo', version: 'demo' })),
    http.get(`${base}/home`, () => HttpResponse.json({ pipelines: [], insights: [], steady: [], needs: [], proposals: [] })),
    http.get(`${base}/alarms`, () => HttpResponse.json({ items: [] })),
    http.get(`${base}/datasets`, () =>
      HttpResponse.json({ items: Object.values(state.datasets).map(({ id, version, status, rowCount, schema }) => ({ id, version, status, rowCount, confirmed: schema.status === 'CONFIRMED', updatedAt: '2026-12-10T08:00:00Z', ...(id === 'olist_orders' ? { family: { id, name: 'Olist store' } } : {}) })) }),
    ),
    http.post(`${base}/datasets`, async ({ request }) => {
      const body = (await request.json()) as { id: string; fileName: string };
      const known = state.datasets[body.id] ?? { ...state.datasets.online_retail, id: body.id, version: 0 };
      state.datasets[body.id] = { ...known, version: known.version + 1, status: 'READY' };
      const upload = { url: `${base}/demo-upload`, fields: { key: `landing/${body.id}/${body.fileName}` }, expiresAt: '2026-12-10T10:00:00Z' };
      return HttpResponse.json({ id: body.id, version: known.version + 1, status: 'PENDING_UPLOAD', upload }, { status: 201 });
    }),
    http.post(`${base}/demo-upload`, () => new HttpResponse(null, { status: 204 })),
    http.get(`${base}/datasets/:id`, ({ params }) => {
      const d = state.datasets[String(params.id)];
      return d ? HttpResponse.json(d) : notFound('dataset');
    }),
    http.get(`${base}/datasets/:id/insights`, ({ params }) => {
      const d = state.datasets[String(params.id)];
      return d ? HttpResponse.json(applyAccepted(buildDemoInsights(d.id, d.version), state.checks[d.id] ?? [])) : notFound('dataset');
    }),
    http.get(`${base}/datasets/:id/profile`, ({ params }) => {
      const d = state.datasets[String(params.id)];
      const columns = demoColumns[String(params.id)] ?? demoColumns.online_retail;
      return d ? HttpResponse.json({ id: d.id, version: d.version, columns }) : notFound('dataset');
    }),
    http.patch(`${base}/datasets/:id/schema`, async ({ params, request }) => {
      const d = state.datasets[String(params.id)];
      if (!d) return notFound('dataset');
      const body = (await request.json()) as SchemaConfirmation;
      d.schema = { ...d.schema, ...body, meanings: body.meanings ?? {}, status: 'CONFIRMED', source: 'user', confirmedBy: 'demo@example.com', confirmedAt: '2026-12-10T09:05:00Z' };
      return HttpResponse.json(d.schema);
    }),
  ];
}

function saveProgram(state: DemoState, body: { specYaml: string; gapsSql: string }) {
  const spec = parse(body.specYaml) as { program?: string; holdout?: number };
  if (!spec?.program) return HttpResponse.json({ code: 'invalid_program', message: 'invalid program', details: [{ path: 'program', message: 'program is required' }] }, { status: 400 });
  if (typeof spec.holdout === 'number' && (spec.holdout < 0.05 || spec.holdout > 0.5)) {
    return HttpResponse.json({ code: 'invalid_program', message: 'invalid program', details: [{ path: 'holdout', message: 'holdout must be from 0.05 to 0.5' }] }, { status: 400 });
  }
  const version = (state.programs[spec.program]?.version ?? 0) + 1;
  state.programs[spec.program] = buildProgram(spec.program, version, body.specYaml, body.gapsSql);
  return HttpResponse.json({ id: spec.program, version, hash: `demo${version}`, warnings: [] }, { status: 201 });
}

export function buildProgramHandlers(base: string, state: DemoState): HttpHandler[] {
  return [
    http.get(`${base}/programs`, () =>
      HttpResponse.json({ items: Object.values(state.programs).map((p) => ({ id: p.id, version: p.version, dataset: p.datasetId, joins: p.joins, lastRunStatus: state.lastRunStatus?.[p.id] })) }),
    ),
    http.post(`${base}/programs/draft`, async ({ request }) => {
      const body = (await request.json()) as { template?: string; goal?: string };
      const appId = body.template ? findTemplateApp(state.apps, body.template) : undefined;
      if (appId && !state.apps.installs[appId]) {
        return HttpResponse.json({ code: 'app_not_installed', message: `template ${body.template} belongs to app ${appId}; install it on the App Store page first`, details: [] }, { status: 400 });
      }
      const template = demoTemplates[body.template ?? (body.goal?.includes('review') ? 'review-request' : 'catalog-fill')];
      return template ? HttpResponse.json({ ...template, problems: [], warnings: [] }) : notFound('template');
    }),
    http.post(`${base}/programs`, async ({ request }) => saveProgram(state, (await request.json()) as { specYaml: string; gapsSql: string })),
    http.get(`${base}/programs/:id`, ({ params }) => {
      const p = state.programs[String(params.id)];
      return p ? HttpResponse.json(p) : notFound('program');
    }),
  ];
}

export function buildDemoHandlers(base: string, state: DemoState = createDemoState()): HttpHandler[] {
  return [...buildBadgeHandlers(base, state), ...buildNavHandlers(base), ...buildDatasetHandlers(base, state), ...buildQuestionHandlers(base, state), ...buildCheckHandlers(base, state.checks, (id) => buildDemoInsights(id, 1).findings), ...buildNeedHandlers(base, (state.needs ??= createNeedState())), ...buildProgramHandlers(base, state), ...buildRunHandlers(base, state), ...buildHealthHandlers(base), ...buildModelViewHandlers(base), ...buildModelHandlers(base), ...buildAppHandlers(base, state.apps), ...buildAgentHandlers(base, (state.agent ??= createAgentState())), ...buildHomeHandlers(base, (state.home ??= createHomeState()), (id) => state.datasets[id]?.rowCount), ...buildStoryHandlers(base, (id) => state.datasets[id]?.rowCount), ...buildBrainHandlers(base, (state.brain ??= createBrainState()), (id) => id in state.datasets), ...buildBriefHandlers(base, (state.briefs ??= createBriefState()), (id) => id in state.datasets), ...buildWorkbenchHandlers(base, (id) => state.datasets[id]?.rowCount, () => ({ datasets: Object.keys(state.datasets), programs: Object.keys(state.programs) })), ...buildDocHandlers(base, (state.docs ??= createDocState())), ...buildFlowHandlers(base, (id) => state.datasets[id]?.rowCount), ...buildTimelineHandlers(base, (id) => state.datasets[id]?.version), ...buildAskHandlers(base), ...buildDemoOrgHandlers(base, state)];
}

function buildDemoOrgHandlers(base: string, state: DemoState): HttpHandler[] {
  const ready = (id: string) => { state.datasets[id] = { ...state.datasets.online_retail, id, version: 1, status: 'READY' }; };
  return [...buildOrgHandlers(base, (state.org ??= createOrgState())), ...buildImportHandlers(base, (state.imports ??= createImportState()), ready), ...buildRecipeHandlers(base, (state.recipes ??= createRecipesState()), (id) => id in state.datasets)];
}

/** buildBadgeHandlers answers the side menu's one wide read from the demo's own lists, so its counts equal the pages. */
function buildBadgeHandlers(base: string, state: DemoState): HttpHandler[] {
  return [
    http.get(`${base}/badges`, () => {
      const briefs = (state.briefs ??= createBriefState());
      const data = Object.keys(state.datasets).reduce((n, id) => n + buildDemoProposals(briefs, id).proposals.filter((p) => p.state === 'open').length, 0);
      const models = DEMO_MODELS.filter((m) => m.health.state === 'attention').length;
      return HttpResponse.json({ data, models, slowPages: [], at: new Date().toISOString() });
    }),
  ];
}
