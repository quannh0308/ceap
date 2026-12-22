import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Detail = components['schemas']['RecipeDetail'];
type Move = components['schemas']['RecipeMove'];
type Run = components['schemas']['RecipeRun'];
type Sentence = components['schemas']['RecipeSentence'];

interface RecipeState {
  bodies: Record<string, unknown>[];
  live: { recipeVersion: number; modelVersion: number };
  moves: Move[];
  runs: Run[];
  next: number;
}

export type RecipesState = Record<string, RecipeState>;

const RID = 'busy-zones';
const AT = '2026-12-21T02:00:00Z';

function body(n: number): Record<string, unknown> {
  return {
    schema: 1, recipeId: RID, title: 'Busy zone-hours in the next 7 days', purpose: 'forecast', unit: { kind: 'zone_hour', key: ['place', 'day', 'hour'] },
    approve: 'every_run',
    blocks: {
      train: { source: 'default', version: 1, settings: { schedule: 'weekly MON 03:00' } },
      score: { source: 'default', version: 1, settings: { schedule: 'daily 02:00' } },
      select: { source: 'default', version: 1, settings: { rule: 'peak', n } },
      send: { source: 'default', version: 1, settings: { kind: 'list_only' } },
    },
  };
}

function wordsOf(b: Record<string, unknown>): Sentence[] {
  const n = ((b.blocks as Record<string, { settings?: { n?: number } }>).select.settings?.n) ?? 10;
  return [
    { block: 'train', sentence: 'It learns again every week on MON 03:00 UTC.', source: 'CEAP default' },
    { block: 'select', sentence: `It picks the ${n} busiest zone-hours of the week.`, source: 'CEAP default' },
    { block: 'send', sentence: 'It keeps the list for you; nothing is sent.', source: 'CEAP default' },
  ];
}

export function createRecipesState(): RecipesState {
  return {};
}

function seed(): RecipeState {
  const blocks = (pairs: [string, number, string][]) => pairs.map(([block, out, sentence]) => ({ block, state: 'passed', costUsd: 0.01, in: out, out, rejected: 0, sentence }));
  return {
    bodies: [body(10), body(12)],
    live: { recipeVersion: 1, modelVersion: 3 },
    moves: [
      { kind: 'accept', to: { recipeVersion: 1, modelVersion: 2 }, by: 'you', at: '2026-12-19T10:00:00Z' },
      { kind: 'auto_promote', from: { recipeVersion: 1, modelVersion: 2 }, to: { recipeVersion: 1, modelVersion: 3 }, by: 'auto', at: '2026-12-21T03:20:00Z' },
    ],
    runs: [
      { flow: 'train', runId: 't-1', state: 'passed', recipeVersion: 1, modelVersion: 3, mode: 'run', startedAt: '2026-12-21T03:00:00Z',
        blocks: blocks([['data', 1300, 'Read 2,184,000 rides.'], ['features', 1300, 'Built lags per band.'], ['target', 1300, 'Rides per zone-hour.'], ['train', 1300, 'Trained model 3.'], ['judge', 1300, 'WAPE 18.3%, 11.2% better than last week.'], ['accept', 1, 'Model 3 is live.']]) },
      { flow: 'score', runId: 's-1', state: 'waiting', recipeVersion: 1, modelVersion: 3, mode: 'practice', startedAt: AT, waitingBlock: 'send',
        blocks: [...blocks([['score', 1300, 'Scored 1,300 zone-hours.'], ['store', 1300, 'Kept the scores.'], ['monitor', 1300, 'No drift.']]),
          { block: 'filter', state: 'passed', costUsd: 0, in: 1300, out: 1248, rejected: 52, sentence: 'Kept 1,248 zone-hours.' },
          ...blocks([['select', 10, 'Picked the 10 busiest zone-hours.'], ['arm', 10, 'Held back 2 as twins.']]), { block: 'send', state: 'waiting' }] },
    ],
    next: 1,
  };
}

function detailOf(s: RecipeState): Detail {
  const live = s.bodies[s.live.recipeVersion - 1];
  return {
    recipe: live, version: s.live.recipeVersion, words: wordsOf(live),
    live: { ...s.live, acceptedBy: 'you', acceptedAt: '2026-12-19T10:00:00Z' },
    versions: s.bodies.map((b, i) => ({ version: i + 1, madeBy: 'you', madeHow: 'person', at: '2026-12-20T09:00:00Z', recipe: b, words: wordsOf(b) })),
    moves: s.moves, runs: s.runs,
  };
}

function moveTo(s: RecipeState, kind: Move['kind'], to: { recipeVersion?: number; modelVersion?: number }): Move {
  const move: Move = { kind, from: { ...s.live }, to: { recipeVersion: to.recipeVersion ?? s.live.recipeVersion, modelVersion: to.modelVersion ?? s.live.modelVersion }, by: 'you', at: new Date().toISOString() };
  s.live = { ...move.to };
  s.moves.push(move);
  return move;
}

function propose(s: RecipeState, block: string, proposal: { source?: string; settings?: Record<string, unknown> }): components['schemas']['RecipeSaved'] {
  const base = structuredClone(s.bodies[s.bodies.length - 1]) as { blocks: Record<string, { source: string; version: number; settings?: unknown }> };
  const old = base.blocks[block] ?? { source: 'default', version: 1 };
  base.blocks[block] = { source: proposal.source ?? 'default', version: old.version + 1, settings: proposal.settings };
  s.bodies.push(base);
  return { saved: true, problems: [], version: s.bodies.length, recipeId: RID };
}

/** buildRecipeHandlers serves one forecast recipe per family in the demo, with moves, roll back and an approval. */
export function buildRecipeHandlers(base: string, state: RecipesState, known: (id: string) => boolean): HttpHandler[] {
  const of = (id: string) => (state[id] ??= seed());
  const p = `${base}/families/:id/recipes`;
  return [
    http.get(p, ({ params }) => HttpResponse.json({ recipes: known(String(params.id)) ? [{ recipeId: RID, title: 'Busy zone-hours in the next 7 days', purpose: 'forecast', unit: 'zone-hour', live: detailOf(of(String(params.id))).live, championMetric: 'WAPE 18.3%', lastListSize: 10 }] : [] })),
    http.post(p, () => HttpResponse.json({ saved: false, problems: [{ field: 'prompt', reason: 'The demo does not make new recipes; the dev and live stages do.' }] })),
    http.get(`${p}/:rid`, ({ params }) => HttpResponse.json(detailOf(of(String(params.id))))),
    http.post(`${p}/:rid/accept`, async ({ params, request }) => HttpResponse.json({ move: moveTo(of(String(params.id)), 'accept', (await request.json()) as { recipeVersion?: number }) })),
    http.post(`${p}/:rid/rollback`, async ({ params, request }) => HttpResponse.json({ move: moveTo(of(String(params.id)), 'rollback', (await request.json()) as { recipeVersion?: number }) })),
    http.post(`${p}/:rid/runs/:runId/approve`, ({ params }) => {
      const run = of(String(params.id)).runs.find((r) => r.runId === params.runId);
      if (run) Object.assign(run, { state: 'passed', waitingBlock: undefined, blocks: run.blocks.map((b) => (b.block === 'send' ? { ...b, state: 'passed', sentence: 'Kept the list; nothing was sent.' } : b)) });
      return HttpResponse.json({ runId: `r-${String(params.runId)}`, flow: 'score', recipeVersion: 1 });
    }),
    http.post(`${p}/:rid/runs`, async ({ request }) => HttpResponse.json({ runId: 'r-demo', flow: ((await request.json()) as { flow: string }).flow, recipeVersion: 1 })),
    http.post(`${p}/:rid/experiments`, () => HttpResponse.json({ runId: 'x-demo', flow: 'experiment', recipeVersion: 2 })),
    http.post(`${p}/:rid/hide`, async ({ request }) => HttpResponse.json({ hidden: ((await request.json()) as { hidden: boolean }).hidden })),
    http.post(`${p}/:rid/blocks/:block`, async ({ params, request }) => HttpResponse.json(propose(of(String(params.id)), String(params.block), (await request.json()) as { settings?: Record<string, unknown> }))),
    http.get(`${p}/:rid/runs/:runId/blocks/:block`, () => HttpResponse.json({ data: { rejectedBy: { opted_out: 12, cool_down: 40 } } })),
  ];
}
