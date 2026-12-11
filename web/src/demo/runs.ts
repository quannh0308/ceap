import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';
import type { DemoState } from './handlers';
import { buildDemoReadout } from './readouts';

type Run = components['schemas']['Run'];
type Preview = components['schemas']['Preview'];
type ConfigRequest = components['schemas']['ExecutorConfigRequest'];

export function buildDemoPreview(programId: string): Preview {
  const ask = programId === 'catalog-fill' ? 'asks_per_owner_per_day' : 'asks_per_person_per_day';
  return {
    datasetRows: 3000,
    gapsFound: 412,
    subjects: 380,
    eligibleGaps: 351,
    eligibleSubjects: 330,
    notEligible: { discontinued: 41, too_recent: 20 },
    proposed: programId === 'catalog-fill' ? { auto_fill: 220, ask: 98, none: 33 } : { ask: 318, none: 33 },
    notes: { not_worth_cost: 33, channel_not_connected: 12 },
    budget: [{ key: ask, proposed: 98, cap: 20, daysNeeded: 5 }],
    holdout: 0,
    holdoutEstimate: 33,
    cost: { usd: 0.42, glueDpuSeconds: 180, athenaBytes: 52428800, paidApiCalls: 0 },
    sample: [
      { gapId: 'g-1', subject: '22142', field: 'Description', eligible: true, proposed: 'auto_fill' },
      { gapId: 'g-2', subject: '84879', field: 'Description', eligible: true, proposed: 'ask' },
      { gapId: 'g-3', subject: '21232', field: 'Description', eligible: false },
    ],
  };
}

function buildRun(state: DemoState, programId: string, mode: Run['mode'], status: Run['status']): Run {
  state.nextRun += 1;
  const runId = `r-demo-${String(state.nextRun).padStart(3, '0')}`;
  const run: Run = {
    runId, programId, programVersion: state.programs[programId]?.version ?? 1, datasetVersion: 1, mode, status,
    runDay: '2026-12-10', startedAt: `2026-12-10T09:${String(state.nextRun).padStart(2, '0')}:00Z`,
    preview: buildDemoPreview(programId), error: null,
  };
  state.runs[runId] = run;
  state.lastRunStatus = { ...state.lastRunStatus, [programId]: status };
  return run;
}

export function seedDemoRuns(state: DemoState): DemoState {
  const seeds: Array<[string, Run['mode'], Run['status'], string]> = [
    ['catalog-fill', 'dry_run', 'succeeded', '2026-12-08T09:00:00Z'],
    ['catalog-fill', 'live', 'succeeded', '2026-12-09T09:00:00Z'],
    ['review-request', 'live', 'succeeded', '2026-12-09T10:00:00Z'],
  ];
  seeds.forEach(([programId, mode, status, startedAt], i) => {
    const runId = `r-seed-${i + 1}`;
    state.runs[runId] = {
      runId, programId, programVersion: state.programs[programId]?.version ?? 1, datasetVersion: 1, mode, status,
      runDay: startedAt.slice(0, 10), startedAt, preview: buildDemoPreview(programId), error: null,
    };
  });
  return state;
}

function buildFix(job: string) {
  const allowed = job.startsWith('ceap-');
  return { fix: { job, enabled: allowed, reason: allowed ? null : 'job_not_allowed' } };
}

function buildHold(hold: NonNullable<ConfigRequest['hold']>) {
  const https = hold.url.startsWith('https://');
  return { hold: { url: hold.url, enabled: https, reason: https ? null : 'invalid_executor_config', secretSet: Boolean(hold.secret) } };
}

function buildConfig(body: ConfigRequest) {
  const channels = Object.fromEntries(
    Object.entries(body.ask?.channels ?? {}).map(([name, c]) => [name, { enabled: true, reason: '', secretSet: Boolean(c?.secret), url: c?.url, from: c?.from }]),
  );
  return {
    ...(body.ask ? { ask: { channels, approvers: body.ask.approvers ?? [], updatedAt: '2026-12-10T09:10:00Z' } } : {}),
    ...(body.fix ? buildFix(body.fix.job) : {}),
    ...(body.hold ? buildHold(body.hold) : {}),
    ...(body.route ? { route: { mode: body.route.mode, url: body.route.url, enabled: true, reason: null, secretSet: Boolean(body.route.secret), test: { ok: true } } } : {}),
  };
}

export function buildRunHandlers(base: string, state: DemoState): HttpHandler[] {
  return [
    http.post(`${base}/programs/:id/preview`, ({ params }) => {
      const run = buildRun(state, String(params.id), 'dry_run', 'succeeded');
      return HttpResponse.json({ runId: run.runId, status: 'running' }, { status: 202 });
    }),
    http.post(`${base}/programs/:id/runs`, ({ params }) => {
      const run = buildRun(state, String(params.id), 'live', 'awaiting_approval');
      return HttpResponse.json({ runId: run.runId, status: run.status }, { status: 201 });
    }),
    http.get(`${base}/programs/:id/runs`, ({ params }) => {
      const runs = Object.values(state.runs).filter((r) => r.programId === params.id).reverse();
      return HttpResponse.json({ items: runs.map(({ runId, mode, status, startedAt }) => ({ runId, mode, status, startedAt })) });
    }),
    http.get(`${base}/runs/:id`, ({ params }) => {
      const run = state.runs[String(params.id)];
      return run ? HttpResponse.json(run) : HttpResponse.json({ code: 'not_found', message: 'run not found', details: [] }, { status: 404 });
    }),
    http.post(`${base}/runs/:id/approve`, async ({ params, request }) => {
      const run = state.runs[String(params.id)];
      if (!run || run.status !== 'awaiting_approval') return HttpResponse.json({ code: 'run_not_awaiting_approval', message: 'the run is not awaiting approval', details: [] }, { status: 409 });
      const body = (await request.json().catch(() => ({}))) as { decision?: string };
      run.status = body.decision === 'reject' ? 'rejected' : 'succeeded';
      state.lastRunStatus = { ...state.lastRunStatus, [run.programId]: run.status };
      return HttpResponse.json({ runId: run.runId, status: run.status, approvedBy: 'demo@example.com', approvedAt: '2026-12-10T09:30:00Z' });
    }),
    http.get(`${base}/programs/:id/readout`, ({ params }) => HttpResponse.json(buildDemoReadout(String(params.id)))),
    ...buildTokenHandlers(base, state),
    http.put(`${base}/programs/:id/actions`, async ({ request }) => HttpResponse.json(buildConfig((await request.json()) as ConfigRequest))),
  ];
}

type Token = components['schemas']['Token'];

function buildTokenHandlers(base: string, state: DemoState): HttpHandler[] {
  return [
    http.get(`${base}/tokens`, () => HttpResponse.json({ items: state.tokens })),
    http.post(`${base}/tokens`, async ({ request }) => {
      const body = (await request.json()) as { programId: string; tools: string[]; uses: number; label?: string };
      const token: Token = { id: `tk_demo${state.tokens.length + 1}`, programId: body.programId, tools: body.tools, usesLeft: body.uses, expiresAt: '2026-12-11T09:00:00Z', revoked: false, label: body.label ?? '' };
      state.tokens.push(token);
      return HttpResponse.json({ ...token, secret: `ceap_at_${token.id}.demo-secret-shown-once` }, { status: 201 });
    }),
    http.delete(`${base}/tokens/:id`, ({ params }) => {
      state.tokens = state.tokens.map((t) => (t.id === params.id ? { ...t, revoked: true } : t));
      return new HttpResponse(null, { status: 204 });
    }),
  ];
}
