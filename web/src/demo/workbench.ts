import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type StepCard = components['schemas']['StepCard'];
type Pin = components['schemas']['Pin'];

const STEPS: [number, number, string, string, string][] = [
  [1, 0, 'Problem framing', 'decision, target, unit of analysis, cost of error', 'brief'],
  [1, 1, 'Ingest and parse', 'files to tables, schema, versions', 'details/tables'],
  [1, 2, 'First look at the data (EDA)', 'distributions, missing values, distinct counts, time coverage', 'quality'],
  [1, 3, 'Clean and resolve', 'quality issues, status columns, personal data masked', 'quality'],
  [1, 4, 'Insights', 'mined facts and the questions your data can answer', ''],
  [1, 5, 'Label and features', 'labels, point-in-time features, label checks', 'brain'],
  [1, 6, 'Baseline vs model', 'time-based split, AUC, calibration, the champion bar', 'brain'],
  [1, 7, 'Decision policy', 'actions ranked by expected outcomes, holdout test', 'actions'],
  [2, 1, 'Monitor', 'data drift and label delay per model', 'brain'],
  [2, 2, 'Shadow inference', 'score new data with the champion and a challenger', 'brain'],
  [2, 3, 'Gap analysis', 'where the error comes from, by slice and feature', 'brain'],
  [2, 4, 'Remedy ladder', 'the cheapest repair whose trigger holds', 'brain'],
  [2, 5, 'Gate', 'a model must pass the bar before an action uses it', 'brain'],
];

const CAPABILITY = ['partial', 'partial', 'built', 'partial', 'built', 'built', 'built', 'partial', 'partial', 'missing', 'missing', 'partial', 'built'];

function pinId(key: string): string {
  let h = 0;
  for (const ch of key) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return h.toString(16).padStart(8, '0').repeat(8);
}

export const demoPins: Record<string, Pin> = {};

export function pinDemo(family: string, label: string, value: number, unit = 'count'): string {
  const pin = pinId(`${family}:${label}`);
  demoPins[pin] = { id: pin, kind: 'job', label, value, job: 'ingest', runId: `${family}@1`, output: label, reads: [{ dataset: family, version: 1 }], params: { family, unit } };
  return pin;
}

const PERSON_STEPS = new Set(['1-0', '1-7', '2-4']);

/** demoRuns says who starts a demo step and when it runs, as the API's StepCard runs words do. */
function demoRuns(loop: number, n: number): StepCard['runs'] {
  if (PERSON_STEPS.has(`${loop}-${n}`)) return { starts: 'person', words: 'Runs when a person accepts an action.' };
  if (loop === 2 || n >= 5) return { starts: 'schedule', flow: 'relearn', words: 'Runs on its own every Monday 03:00 UTC. Not run yet. Next: Mon 21 Dec 03:00 UTC.' };
  return { starts: 'inside_load', flow: 'new_data', words: 'Runs inside the load, in the flow When new data lands. Last run 18 Dec 22:20 UTC. Next: after the next load.' };
}

export function buildDemoPipeline(id: string, rows: number) {
  const counted = (label: string, value: number, unit = 'count') => ({ label, value, unit, pin: pinDemo(id, label, value, unit) });
  const texts: Record<string, [string, string, string?, ReturnType<typeof counted>[]?]> = {
    '1-0': ['done', 'No brief yet: CEAP set its goals from the data alone.'],
    '1-1': ['done', `1 table ready, ${rows.toLocaleString('en-US')} rows.`, undefined, [counted('rows', rows)]],
    '1-2': ['done', 'Columns profiled, 2 checks failed.', undefined, [counted('checks failed', 2)]],
    '1-3': ['attention', '1 quality issue open.', 'Open Quality to see each issue and who can fix it.', [counted('quality issue open', 1)]],
    '1-4': ['done', '5 facts mined from the data.', undefined, [counted('facts mined', 5)]],
    '1-5': ['not_run', 'CEAP has not learned from this family yet.', 'Press Learn on What CEAP learned.'],
    '1-6': ['not_run', 'CEAP has not learned from this family yet.', 'Press Learn on What CEAP learned.'],
    '1-7': ['not_run', '3 actions ranked; none started.', 'Start the top action on Actions.', [counted('actions ranked', 3)]],
  };
  const cards: StepCard[] = STEPS.map(([loop, number, name, does, link]) => {
    const [state, text, next, counts] = texts[`${loop}-${number}`] ?? ['not_run', 'Not run yet.'];
    return { loop, number, name, does, link, state, text, next, counts: counts ?? [], runs: demoRuns(loop, number) };
  });
  const pipeline = { id, name: id, span: `${rows.toLocaleString('en-US')} rows`, coldStart: cards.filter((c) => c.loop === 1), production: cards.filter((c) => c.loop === 2) };
  return { pipeline };
}

export function buildWorkbenchHandlers(base: string, rowsOf: (id: string) => number | undefined, names: () => { datasets: string[]; programs: string[] }): HttpHandler[] {
  const missing = () => HttpResponse.json({ code: 'not_found', message: 'not found', details: [] }, { status: 404 });
  return [
    http.get(`${base}/families/:id/pipeline`, ({ params }) => {
      const rows = rowsOf(String(params.id));
      if (rows === undefined) return missing();
      return HttpResponse.json(buildDemoPipeline(String(params.id), rows).pipeline);
    }),
    http.get(`${base}/pins/:id`, ({ params }) => (demoPins[String(params.id)] ? HttpResponse.json(demoPins[String(params.id)]) : missing())),
    http.post(`${base}/pins/:id/rerun`, ({ params }) => HttpResponse.json({ id: String(params.id), same: true, result: [] })),
    http.get(`${base}/about/capabilities`, () => HttpResponse.json({
      items: STEPS.map(([loop, number, name, does], i) => ({ loop, number, name, does, capability: CAPABILITY[i], planned: CAPABILITY[i] === 'built' ? undefined : 'planned' })),
    })),
    http.get(`${base}/search`, ({ request }) => {
      const q = (new URL(request.url).searchParams.get('q') ?? '').toLowerCase();
      const { datasets, programs } = names();
      const items = [
        ...datasets.map((d) => ({ kind: 'dataset', id: d, label: d, to: `/data/${d}` })),
        ...programs.map((p) => ({ kind: 'program', id: p, label: p, to: `/programs/${p}` })),
      ].filter((h) => h.label.includes(q));
      return HttpResponse.json({ items: items.slice(0, 20) });
    }),
  ];
}
