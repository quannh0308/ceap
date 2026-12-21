import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';
import { countActions, countSteps, countTally } from '../pages/data/DataHomeLayout';
import { countInUse } from '../pages/data/brainWords';
import { countOpen } from '../pages/data/proposalWords';
import { describeJudge, FINDER_COLUMNS, readState } from '../pages/work/FinderRuns';

type Schemas = components['schemas'];

async function read<T>(url: URL): Promise<T | undefined> {
  const r = await fetch(url);
  return r.ok ? ((await r.json()) as T) : undefined;
}

async function readFinders(id: string, at: (path: string) => URL): Promise<Schemas['FinderStateRow']> {
  const pages = await Promise.all(FINDER_COLUMNS.map((c) => read<Schemas['ModelPage']>(at(`/families/${id}/models/${c.finder}`))));
  const finders = FINDER_COLUMNS.map((c, i): Schemas['FinderState'] => {
    const page = pages[i];
    return page ? { finder: c.finder, state: readState(page), note: describeJudge(page) || undefined } : { finder: c.finder, state: 'not_run' };
  });
  return { id, finders, runs: pages.reduce((n, p) => n + (p?.runs.filter((r) => r.state !== 'skipped').length ?? 0), 0) };
}

function countReady(state: string | undefined, n: number | undefined): string | undefined {
  return state === 'ready' && n !== undefined ? n.toLocaleString('en-US') : undefined;
}

async function readNav(id: string, at: (path: string) => URL): Promise<Schemas['FamilyNav']> {
  const [pipeline, flows, brief, proposals, customers, actions, brain, products] = await Promise.all([
    read<Schemas['Pipeline']>(at(`/families/${id}/pipeline`)),
    read<Schemas['Flows']>(at(`/families/${id}/flows`)),
    read<Schemas['DataBrief']>(at(`/datasets/${id}/brief`)),
    read<Schemas['DataProposals']>(at(`/datasets/${id}/proposals`)),
    read<Schemas['DatasetCustomers']>(at(`/datasets/${id}/customers`)),
    read<Schemas['DatasetActions']>(at(`/datasets/${id}/actions`)),
    read<Schemas['DataBrain']>(at(`/datasets/${id}/brain`)),
    read<Schemas['DatasetProducts']>(at(`/datasets/${id}/products?limit=1`)),
  ]);
  return {
    id, pipeline: countSteps(pipeline, flows), proposals: countOpen(proposals?.proposals), brief: countBrief(brief),
    products: countProducts(products), customers: countReady(customers?.state, customers?.people), actions: countAll(proposals, actions), brain: countInUse(brain),
  };
}

function countBrief(brief?: Schemas['DataBrief']): string | undefined {
  return brief?.mode === 'brief' ? `v${brief.version ?? 1}` : undefined;
}

function countProducts(products?: Schemas['DatasetProducts']): string | undefined {
  return countReady(products?.state, products?.filters.find((f) => f.filter === 'all')?.count ?? products?.total);
}

function countAll(proposals?: Schemas['DataProposals'], actions?: Schemas['DatasetActions']): string | undefined {
  const tally = proposals?.tally ?? actions?.tally;
  if (tally) return countTally(tally);
  return actions && proposals ? countActions(actions.actions, proposals.business?.length) : undefined;
}

/** buildNavHandlers answers the two one-call reads from the demo's own routes, as the API reads its own handlers. */
export function buildNavHandlers(base: string): HttpHandler[] {
  return [
    http.get(`${base}/models/finders`, async ({ request }) => {
      const sent = new URL(request.url).searchParams.getAll('ids');
      if (sent.length !== 1) return HttpResponse.json({ code: 'invalid_request', message: "ids: parameter 'ids' is not exploded, but is specified multiple times" }, { status: 400 });
      const ids = sent[0].split(',').filter(Boolean);
      const rows = await Promise.all(ids.map((id) => readFinders(id, (path) => new URL(`${base}${path}`, request.url))));
      return HttpResponse.json({ rows } satisfies Schemas['FinderStates']);
    }),
    http.get(`${base}/families/:id/nav`, async ({ params, request }) =>
      HttpResponse.json(await readNav(String(params.id), (path) => new URL(`${base}${path}`, request.url)))),
  ];
}
