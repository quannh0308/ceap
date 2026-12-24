import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Flows = components['schemas']['Flows'];
type Understood = components['schemas']['Understood'];

const ARN = 'arn:aws:states:REGION:ACCOUNT:execution:ceap-demo-ingest:EXAMPLE';

/** refusedRecipeFlow is a recipe flow whose last run CEAP refused. */
function refusedRecipeFlow(id: string): Flows['flows'][number] {
  return {
    id: 'recipe-train:club-renewal', kind: 'recipe-train', state: 'live', title: 'Learn which members renew: learn', drift: false, running: false, slower: false,
    link: `/data/${id}/recipes/club-renewal`, triggers: [{ words: 'Every Monday 02:00 UTC', enabled: true }],
    note: 'CEAP refused the last run: the train window has 12 positives and 40 negatives; it needs 500 of each. A scheduled run is refused again until the data holds enough examples.',
    steps: ['Read the data', 'Build the inputs', 'Say what it learns', 'Train a model', 'Check the model', 'Make it live'].map((name) => ({
      name, state: 'refused' as const, reason: 'CEAP refused the last run: the train window has 12 positives and 40 negatives; it needs 500 of each.',
    })),
  } as Flows['flows'][number];
}

type Diagram = NonNullable<Flows['flows'][number]['diagram']>;

/** demoDiagram is the recorded architecture of the demo pick flow: one function runs six steps, a job the measure, and
 * the send never ran a list. */
function demoDiagram(): Diagram {
  const blocks = ['score', 'store', 'filter', 'select', 'arm', 'send', 'measure'];
  const names = ['Score each order', 'Store the scores', 'Drop who may not be asked', 'Pick the targets', 'Hold some back to measure', 'Send the list', 'Measure the result'];
  const nodes: Diagram['nodes'] = blocks.map((b, i) => ({ id: `step:${b}`, role: 'step', name: names[i], state: 'in_use', step: i, service: b === 'measure' ? 'glue' : 'lambda' }));
  nodes.push(
    { id: 'compute:lambda:ceap-demo-blockrun', role: 'compute', service: 'lambda', name: 'ceap-demo-blockrun', state: 'in_use' },
    { id: 'compute:glue:ceap-demo-recipe', role: 'compute', service: 'glue', name: 'ceap-demo-recipe', state: 'in_use' },
    { id: 'data:athena:ds_demo_scores', role: 'data', service: 'athena', name: 'ds_demo_scores', state: 'in_use' },
    { id: 'data:s3:ceap-demo-artifacts', role: 'data', service: 's3', name: 'ceap-demo-artifacts', state: 'in_use' },
    { id: 'data:ddb:ceap-demo', role: 'data', service: 'ddb', name: 'ceap-demo', state: 'in_use' },
  );
  const edges: Diagram['edges'] = blocks.slice(0, 6).map((b) => ({ from: 'compute:lambda:ceap-demo-blockrun', to: `step:${b}`, verb: 'runs' }));
  edges.push({ from: 'compute:glue:ceap-demo-recipe', to: 'step:measure', verb: 'runs' },
    { from: 'data:athena:ds_demo_scores', to: 'step:score', verb: 'reads' },
    { from: 'step:score', to: 'data:s3:ceap-demo-artifacts', verb: 'writes', label: 'executions/' },
    { from: 'data:ddb:ceap-demo', to: 'step:filter', verb: 'reads' });
  return { machine: 'ceap-demo-recipe-score', machineState: 'in_use', nodes, edges };
}

/** pickRecipeFlow is a recipe flow whose newest run was a practice run that lost to its baseline. */
export function pickRecipeFlow(id: string): Flows['flows'][number] {
  const at = '2026-12-22T13:49:38Z';
  const rec = (block: string) => `/data/${id}/recipes/slow-orders?block=${block}&run=r-demo-2`;
  const lambda = (block: string, extra: Partial<NonNullable<Flows['flows'][number]['steps'][number]['engineer']>> = {}) => ({
    service: 'lambda', resource: 'ceap-demo-blockrun', states: [], record: rec(block), runId: 'r-demo-2', ...extra,
  });
  return {
    id: 'recipe-score:slow-orders', kind: 'recipe-score', state: 'live', title: 'Slowest orders a day: pick targets', drift: false, running: false, slower: false,
    link: `/data/${id}/recipes/slow-orders`, triggers: [{ words: 'When you press Run', enabled: true }],
    lastRun: { runId: 'r-demo-2', at, result: 'succeeded', seconds: 48, source: 'run_record' },
    verdict: { words: 'Practice run of 22 Dec 2026: worse than the baseline.', next: "Don't send yet: change the recipe and run the practice again.", tone: 'bad' },
    model: { name: 'model version 2', link: `/data/${id}/recipes/slow-orders?block=train` },
    history: [
      { runId: 'r-demo-2', at, result: 'succeeded', words: 'practice, picked 140, worse than the baseline' },
      { runId: 'r-demo-1', at: '2026-12-21T13:40:00Z', result: 'failed', words: 'practice, failed' },
    ],
    diagram: demoDiagram(),
    steps: [
      { name: 'Score each order', block: 'score', group: 'score', state: 'done', rowsIn: 34944, rowsOut: 17472, costUsd: 0, lastSeconds: 12, text: 'Read 17,472 orders.', engineer: lambda('score', { tables: ['ds_demo__scores_slow_orders'] }) },
      { name: 'Store the scores', block: 'store', group: 'score', state: 'done', rowsIn: 17472, rowsOut: 17472, costUsd: 0, text: 'Stored 17,472 scored orders.', engineer: lambda('store') },
      { name: 'Drop who may not be asked', block: 'filter', group: 'choose', state: 'done', rowsIn: 17472, rowsOut: 15190, rejected: 2282, costUsd: 0,
        reasons: [{ key: 'rule:enough_items', words: 'break the rule "items is at least 2"', count: 2282 }], text: 'Kept 15,190 of 17,472 orders.', engineer: lambda('filter') },
      { name: 'Pick the targets', block: 'select', group: 'choose', state: 'done', rowsIn: 15190, rowsOut: 140, costUsd: 0, text: 'Picked 140 of 15,190 orders.', engineer: lambda('select') },
      { name: 'Hold some back to measure', block: 'arm', group: 'send', state: 'done', rowsIn: 140, rowsOut: 280, costUsd: 0, text: 'Wrote the list: 140 treated and 140 held out.', engineer: lambda('arm', { output: 'recipe-runs/r-demo-2/arm.json' }) },
      { name: 'Send the list', block: 'send', group: 'send', state: 'skipped', reason: 'Practice: nothing sent.', text: 'Practice: nothing sent.', rowsIn: 280, rowsOut: 0, costUsd: 0, engineer: lambda('send') },
      { name: 'Measure the result', block: 'measure', group: 'send', state: 'done', verdict: 'lost', costUsd: 0, text: 'The picked orders were 10.7% faster than the baseline. This is worse than the baseline.', engineer: { service: 'glue', resource: 'ceap-demo-recipe', states: [], record: rec('measure'), runId: 'r-demo-2' } },
    ],
  } as Flows['flows'][number];
}

export function buildDemoFlows(id: string): Flows {
  const at = '2026-12-16T14:02:00Z';
  return {
    id, moreProposed: 1, engineer: true,
    flows: [
      {
        id: 'new_data', kind: 'new_data', state: 'live', title: 'When new data lands', drift: false, running: false, slower: false, link: `/data/${id}#load-times`,
        triggers: [{ words: 'When you upload a file', enabled: true, resource: 'ceap-demo-upload' }, { words: 'When an import runs', enabled: true }],
        lastRun: { runId: 'version 3', at, result: 'succeeded', seconds: 540, source: 'version_item', execution: ARN },
        typical: { seconds: 480, runs: 3, source: 'version_item' },
        cost: { perRunUsd: 0.21, perMonthUsd: 0.63, source: 'gate', estimate: false },
        steps: ['Read the new file', 'Load the new version', 'Profile the columns', 'Check the data', 'Build the summary', 'Find questions to ask', 'Mark it ready'].map((name) => ({
          name, state: 'done' as const, typicalSeconds: name === 'Load the new version' ? 300 : undefined,
          engineer: { service: 'stepfunctions', resource: 'ceap-demo-ingest', states: [name.split(' ')[0]] },
        })),
      },
      {
        id: 'campaign:catalog-fill', kind: 'campaign', state: 'live', title: 'Weekly review', drift: false, running: false, slower: false,
        triggers: [{ words: 'Every Monday 09:00 UTC', enabled: true }], nextRun: '2026-12-21T09:00:00Z',
        lastRun: { runId: 'run-demo-1', at, result: 'awaiting_approval', source: 'run_record' },
        steps: [
          { name: 'Approve the run', state: 'waiting_for_you', needs: 'Approve the run before CEAP sends anything.', link: '/programs/catalog-fill' },
          { name: 'Find customers to ask', state: 'not_started' }, { name: 'Hold back 10% as control', state: 'not_started' },
          { name: 'Keep to the limits', state: 'not_started' }, { name: 'Send the ask', state: 'not_started' }, { name: 'Record results', state: 'not_started' },
        ],
      },
      {
        id: 'proposed:status-columns', kind: 'status_columns', state: 'proposed', title: 'Write status columns on every record', drift: false, running: false, slower: false,
        decision: 'Turn on in Actions', link: 'actions', firstSeconds: 90, triggers: [{ words: 'After each new version and each campaign run', enabled: true }],
        cost: { perRunUsd: 0.02, perMonthUsd: 0.08, source: 'estimate', estimate: true },
        steps: [{ name: 'Write quality flag, segment, next step', state: 'not_started' }, { name: 'Update the summary', state: 'not_started' }],
      },
      refusedRecipeFlow(id),
      pickRecipeFlow(id),
    ] as Flows['flows'],
  };
}

export function buildDemoUnderstood(id: string, rows: number): Understood {
  return {
    id, name: id, engineer: true,
    lanes: [
      { name: 'Your data', cards: [{ id: `t:${id}`, icon: 'document', title: 'Orders 2016-2018', line: `${rows.toLocaleString('en-US')} orders, events in time`, dashed: false, link: 'details/tables', engineer: { icon: 's3tables', names: [id] } }] },
      { name: 'What CEAP read', cards: [
        { id: 'c:story', icon: 'search', title: 'What the data says', line: '6 statements, 4 questions asked', dashed: false, link: '#story' },
        { id: 'c:quality', icon: 'search', title: 'Data quality', line: 'No finding blocks an answer', dashed: false, link: 'quality' },
      ] },
      { name: 'What CEAP can predict', cards: [{ id: 'm:low-score', icon: 'gear', title: 'Low score model', line: 'Scores each order, proposed', badge: 'GATE', dashed: true, link: 'brain' }] },
      { name: 'What CEAP proposes', cards: [{ id: 'p:count', icon: 'chat', title: '3 actions', line: 'In Actions', badge: 'PERSON', dashed: false, link: 'actions' }] },
    ],
    arrows: [{ from: `t:${id}`, to: 'c:story' }],
  };
}

/** buildDemoFindings is what the models found on the demo's order table: one passed group finder, the forecast skipped. */
export function buildDemoFindings(id: string): components['schemas']['ModelFindings'] {
  if (id !== 'olist_orders') return { id, items: [], skipped: [] };
  return {
    id, version: 1,
    items: [{ finder: 'segments', text: 'Three kinds of customers: one-time buyers, gift buyers and repeat buyers.', chip: 'Groups, stable 0.9', link: 'models/segments', version: 1,
      judge: { name: 'ari', value: 0.91, bar: 0.8, passed: true } }],
    skipped: [{ finder: 'forecast', reason: 'No forecast: the orders end in Oct 2018.' }],
  };
}

/** buildDemoModelPage is one demo finder page: the group finder passed, every other finder has not run. */
export function buildDemoModelPage(id: string, finder: components['schemas']['FinderName']): components['schemas']['ModelPage'] {
  const title = { forecast: 'Forecast', segments: 'Groups', anomalies: 'Unusual days', changes: 'What changed', ideas: 'Ideas tested' }[finder];
  if (id !== 'olist_orders' || finder !== 'segments') {
    return { id, finder, title, version: 1, found: [], runs: [], older: [], hidden: finder === 'forecast' ? 'No forecast: the orders end in Oct 2018.' : 'Not run yet on version 1. The models run on their own after each load.' };
  }
  return {
    id, finder, title, version: 1, older: [],
    judge: { name: 'ari', value: 0.91, bar: 0.8, passed: true },
    check: 'The check: group stability (the same groups when the data is split) is 0.91; the bar is 0.80. It passed, so the result shows on the Summary.',
    found: [{ text: 'One-time buyers: 61,200 customers.' }, { text: 'Gift buyers: 21,400 customers.' }, { text: 'Repeat buyers: 13,500 customers.' }],
    runs: [{ finder, version: 1, runId: 'demo-1', state: 'succeeded', endedAt: '2026-12-19T04:10:00Z', judge: { name: 'ari', value: 0.91, bar: 0.8, passed: true } }],
  };
}

export function buildFlowHandlers(base: string, rowsOf: (id: string) => number | undefined): HttpHandler[] {
  return [
    http.get(`${base}/families/:id/flows`, ({ params }) => HttpResponse.json(buildDemoFlows(String(params.id)))),
    http.get(`${base}/families/:id/findings`, ({ params }) => HttpResponse.json(buildDemoFindings(String(params.id)))),
    http.get(`${base}/families/:id/models/:finder`, ({ params }) =>
      HttpResponse.json(buildDemoModelPage(String(params.id), String(params.finder) as components['schemas']['FinderName']))),
    http.get(`${base}/families/:id/peak-replay`, () => HttpResponse.json({ state: 'none', label: 'replay, not a test' })),
    http.get(`${base}/families/:id/hypotheses`, ({ params }) => HttpResponse.json({ id: String(params.id), items: [], novelHeld: 0 })),
    http.get(`${base}/families/:id/understood`, ({ params }) => HttpResponse.json(buildDemoUnderstood(String(params.id), rowsOf(String(params.id)) ?? 0))),
  ];
}
