import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Source = components['schemas']['Source'];
type SourceRegistration = components['schemas']['SourceRegistration'];
type Import = components['schemas']['Import'];

export interface ImportState {
  sources: Record<string, Source>;
  imports: Record<string, Import>;
}

export function createImportState(): ImportState {
  return { sources: {}, imports: {} };
}

const COPIER = 'arn:aws:iam::123456789012:role/ceap-demo-copier';

function describePolicy(s: SourceRegistration): string | undefined {
  if (s.access !== 'bucket-policy') return undefined;
  return JSON.stringify({ bucketPolicy: [{ Sid: 'CeapReadPrefix', Effect: 'Allow', Principal: { AWS: COPIER }, Action: ['s3:GetObject', 's3:GetObjectVersion'], Resource: `arn:aws:s3:::${s.bucket}/${s.prefix ?? ''}*` }] }, null, 2);
}

function estimateOf(s: Source): Import['estimate'] {
  const files = s.kind === 'url' ? 1 : 10;
  return { id: 'demo-estimate', objects: files, bytes: files * 70_300, usd: 0.0001, inputs: [`${files} objects in ${files} copy steps`, '8 day landing copy at 0.023 USD per GB-month'] };
}

/** buildImportHandlers answers the source and import routes: a check passes, the listing ends at once, the copy ends READY. */
export function buildImportHandlers(base: string, state: ImportState, onReady: (id: string) => void): HttpHandler[] {
  return [
    http.post(`${base}/sources`, async ({ request }) => {
      const body = (await request.json()) as SourceRegistration;
      const s: Source = { ...body, unit: 'u_root', createdAt: '2026-12-16T10:00:00Z', region: 'us-east-1', policy: describePolicy(body) };
      state.sources[s.id] = s;
      return HttpResponse.json(s, { status: 201 });
    }),
    http.post(`${base}/sources/:id/check`, ({ params }) => {
      const s = state.sources[String(params.id)];
      if (!s) return HttpResponse.json({ code: 'not_found', message: 'not found', details: [] }, { status: 404 });
      s.check = { ok: true, checkedAt: '2026-12-16T10:01:00Z', sampleKey: s.url ?? `${s.prefix ?? ''}1800.csv`, problems: [] };
      return HttpResponse.json(s);
    }),
    http.post(`${base}/datasets/:id/imports`, async ({ params, request }) => {
      const body = (await request.json()) as { source: string };
      const id = String(params.id);
      state.imports[id] = { id, version: 1, source: body.source, status: 'ESTIMATED', format: 'csv', estimate: estimateOf(state.sources[body.source]) };
      return HttpResponse.json({ id, version: 1, source: body.source, status: 'LISTING' }, { status: 202 });
    }),
    http.get(`${base}/datasets/:id/imports/:version`, ({ params }) => HttpResponse.json(state.imports[String(params.id)])),
    http.post(`${base}/datasets/:id/imports/:version/start`, ({ params }) => {
      const imp = state.imports[String(params.id)];
      imp.status = 'COPYING';
      onReady(imp.id);
      return HttpResponse.json(imp, { status: 202 });
    }),
  ];
}
