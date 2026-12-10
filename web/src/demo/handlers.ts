import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';
import { buildDemoDatasets, demoColumns } from './fixtures';

type SchemaConfirmation = components['schemas']['SchemaConfirmation'];

export interface DemoState {
  datasets: ReturnType<typeof buildDemoDatasets>;
}

export function createDemoState(): DemoState {
  return { datasets: buildDemoDatasets() };
}

function notFound(what: string) {
  return HttpResponse.json({ code: 'not_found', message: `${what} not found`, details: [] }, { status: 404 });
}

export function buildDatasetHandlers(base: string, state: DemoState): HttpHandler[] {
  return [
    http.get(`${base}/datasets`, () =>
      HttpResponse.json({ items: Object.values(state.datasets).map(({ id, version, status, rowCount }) => ({ id, version, status, rowCount })) }),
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

export function buildDemoHandlers(base: string, state: DemoState = createDemoState()): HttpHandler[] {
  return [...buildDatasetHandlers(base, state)];
}
